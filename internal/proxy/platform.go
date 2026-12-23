package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"capybara/internal/doh"
)

var (
	errRelay    = errors.New("代理 DNS 转发服务未就绪, 请修复并启动")
	errRelayCA  = errors.New("代理 DNS 缺少 ca-bundle 证书包, 请修复并启动")
	errStartup  = errors.New("代理服务启动失败, 请检查内核, 监听端口和配置")
	errFirewall = errors.New("透明代理网络未就绪, 请检查防火墙, 路由和依赖")
	errPackages = errors.New("安装透明代理组件失败, 请检查软件源, 存储空间和内核版本")
)

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func platformCheck(c Config, installed bool) error {
	if err := platformAssetState(platformAssets(), installed); err != nil {
		return err
	}
	matches, err := platformLinks(c.Enabled)
	if err != nil {
		return err
	}
	if !matches {
		return errors.New("代理开机启动配置已变化, 请修复服务")
	}
	if c.Enabled {
		if !exists(caBundle) {
			return errRelayCA
		}
		if c.Relay != "" && (!sameRelay(c) || !exists(runDir+"/dns.json")) {
			return errRelay
		}
		if !nodeDNSReady(runDir, c.NodeDNS) {
			return errors.New("节点与订阅 DNS 配置未生效, 请修复并启动")
		}
		if !exists(runDir+"/active") || !exists(runDir+"/applied") {
			return errFirewall
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if !programListenerReady(ctx, c) {
			return errors.New("卡皮巴拉更新代理未就绪, 请修复并启动")
		}
		if !dohListenerReady(ctx, c) {
			return errors.New("系统 DoH 代理未就绪, 请修复并启动")
		}
		if err := firewallInclude(ctx, "check"); err != nil {
			return err
		}
	}
	return nil
}

func runService(ctx context.Context, action string) error {
	if exec.CommandContext(ctx, initScript, action).Run() != nil {
		return errStartup
	}
	return nil
}

func platformApply(ctx context.Context, c Config, installed bool) error {
	files := platformAssets()
	for _, f := range files {
		if _, err := f.inspect(); err != nil {
			return err
		}
	}
	linksMatch, err := platformLinks(c.Enabled)
	if err != nil {
		return err
	}
	if installed {
		if err := syncPlatformAssets(files, true); err != nil {
			return err
		}
	}
	if !c.Enabled {
		if exists(initScript) {
			if !linksMatch {
				if err := runService(ctx, "disable"); err != nil {
					return err
				}
			}
			if err := runService(ctx, "stop"); err != nil {
				return err
			}
		}
		if exists(runDir) && exists(networkScript) {
			if exec.CommandContext(ctx, "/usr/bin/ucode", networkScript, "stop").Run() != nil {
				return errFirewall
			}
		}
		if err := firewallInclude(ctx, "off"); err != nil {
			return err
		}
		if !installed {
			if err := syncPlatformAssets(files, false); err != nil {
				return err
			}
		}
		return platformCheck(c, installed)
	}
	if err := firewallInclude(ctx, "on"); err != nil {
		return err
	}
	if err := firewallInclude(ctx, "check"); err != nil {
		return err
	}
	if !linksMatch {
		if err := runService(ctx, "enable"); err != nil {
			return err
		}
	}
	// 从旧模板升级或切换转发器二进制时重新创建 procd 实例. 普通编辑沿用原进程.
	if sameCore() && sameRelay(c) && exists(runDir+"/active") && coreReady(ctx, c) {
		if err := runService(ctx, "reload"); err != nil {
			return err
		}
	} else {
		if err := runService(ctx, "stop"); err != nil {
			return err
		}
		if err := waitForPorts(ctx, c); err != nil {
			return err
		}
		if err := runService(ctx, "start"); err != nil {
			return err
		}
	}
	// procd 接收请求后异步拉起核心. 等到本机控制器版本与目标一致, 由上层事务再次回读.
	for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); {
		if sameCore() && sameRelay(c) && coreReady(ctx, c) && relayReady(ctx, c) && programListenerReady(ctx, c) && dohListenerReady(ctx, c) {
			return platformCheck(c, installed)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return errStartup
}

// procd 先确认停止请求, 旧实例可能仍在关闭连接.
func waitForPorts(ctx context.Context, c Config) error {
	deadline := time.Now().Add(5 * time.Second)
	ports := servicePorts(c)
	for {
		err := checkPorts(ctx, ports...)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// 校验执行文件 inode 来区分正在运行的旧版本和外部安装的 Mihomo.
func sameCore() bool {
	return sameProgram(Root + "/mihomo")
}

func sameRelay(c Config) bool {
	if c.Relay == "" {
		return !exists(runDir + "/relay")
	}
	return sameProgram(Root + "/dnsrelay-" + c.Relay)
}

func sameProgram(path string) bool {
	wanted, err := os.Stat(path)
	if err != nil {
		return false
	}
	paths, _ := filepath.Glob("/proc/[0-9]*/exe")
	for _, path := range paths {
		if running, err := os.Stat(path); err == nil && os.SameFile(wanted, running) {
			return true
		}
	}
	return false
}

// 端口就绪后再确认变更. 本地握手只检查监听, 不依赖外部 DNS 服务可达.
func relayReady(ctx context.Context, c Config) bool {
	if c.Relay == "" {
		return true
	}
	ports := []int{19053}
	if len(c.Devices) > 0 {
		// 控制器会先于规则库和出口开放. 等待初始化结束再确认启动成功.
		var rules coreRulesStatus
		if !localController(c).call(ctx, http.MethodGet, "/providers/rules", &rules) || rules.Providers["domain-cn"].RuleCount == 0 {
			return false
		}
		ports = append(ports, 19054, 19055)
	}
	for _, port := range ports {
		if !localPortReady(ctx, port) {
			return false
		}
	}
	return true
}

func programListenerReady(ctx context.Context, c Config) bool {
	return c.ProgramUpdateTarget == "" || localPortReady(ctx, programUpdatePort)
}

func dohListenerReady(ctx context.Context, c Config) bool {
	return !expectsDoHListener(c) || localPortReady(ctx, doh.ProxyPort)
}

func localPortReady(ctx context.Context, port int) bool {
	d := net.Dialer{Timeout: 250 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
