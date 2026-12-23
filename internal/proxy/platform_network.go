package proxy

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"strconv"
	"strings"

	"capybara/internal/doh"
	"capybara/internal/openwrt"
)

func ipFull(ctx context.Context) bool {
	return exec.CommandContext(ctx, "/sbin/ip", "-Version").Run() == nil
}

const caBundle = "/etc/ssl/certs/ca-certificates.crt"

// 仅用户主动安装/修复时运行. ip-full 提供带掩码的策略路由, 启用前确认内核已加载模块.
func platformMissing(ctx context.Context) []string {
	var missing []string
	if !exists("/sys/module/nft_tproxy") && exec.CommandContext(ctx, "/sbin/modprobe", "nft_tproxy").Run() != nil {
		missing = append(missing, "kmod-nft-tproxy")
	}
	if !exists(caBundle) {
		missing = append(missing, "ca-bundle")
	}
	if !ipFull(ctx) {
		missing = append(missing, "ip-full")
	}
	for _, pkg := range []string{"uclient", "uloop"} {
		if !exists("/usr/lib/ucode/" + pkg + ".so") {
			missing = append(missing, "ucode-mod-"+pkg)
		}
	}
	return missing
}

func platformDeps(ctx context.Context) error {
	missing := platformMissing(ctx)
	if len(missing) == 0 {
		return nil
	}
	path, action := "/usr/bin/apk", "add"
	if !exists(path) {
		path, action = "/bin/opkg", "install"
	}
	install := func() error {
		return exec.CommandContext(ctx, path, append([]string{action}, missing...)...).Run()
	}
	if action == "install" || install() != nil {
		if exec.CommandContext(ctx, path, "update").Run() != nil || install() != nil {
			return errPackages
		}
	}
	if len(platformMissing(ctx)) > 0 {
		return errPackages
	}
	return probeRules(ctx, true)
}

func firewallInclude(ctx context.Context, action string) error {
	if action == "on" || action == "off" {
		return openwrt.WithFirewallWrite(ctx, func() error { return commitInclude(ctx, action) })
	}
	return commitInclude(ctx, action)
}

func commitInclude(ctx context.Context, action string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-", action)
	cmd.Stdin = strings.NewReader(script("register.uc"))
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 3 {
			return ErrConflict
		}
		return errFirewall
	}
	if (action == "on" || action == "off") && syncDir("/etc/config") != nil {
		return ErrStorage
	}
	return nil
}

// 升级中断后可能恢复旧模板及旧转发器. 只为当前版本要求新增监听.
func expectsDoHListener(c Config) bool {
	return hasDoHOutlets(c) && c.Relay == relayDigest()
}

func servicePorts(c Config) []int {
	ports := []int{19053, 19054, 19055, 19091, 19092}
	if c.ProgramUpdateTarget != "" {
		ports = append(ports, programUpdatePort)
	}
	if expectsDoHListener(c) {
		ports = append(ports, doh.ProxyPort)
	}
	return ports
}

// 服务启用前检查端口冲突, 避免接管已存在的管理页或其它代理服务.
func checkPorts(ctx context.Context, ports ...int) error {
	for _, number := range ports {
		port := strconv.Itoa(number)
		addr := ":" + port
		loopback := number == 19091 || number == 19054 || number == 19055 || number == programUpdatePort || number == doh.ProxyPort
		if loopback {
			addr = "127.0.0.1:" + port
		}
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			return errors.New("代理端口 " + port + " 已被占用, 请检查其他服务")
		}
		listener.Close()
		if loopback {
			continue
		}
		conn, err := net.ListenPacket("udp", addr)
		if err != nil {
			return errors.New("代理端口 " + port + " 已被占用, 请检查其他服务")
		}
		conn.Close()
	}
	return ctx.Err()
}
