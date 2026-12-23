package proxy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// 写入恢复记录之前确认同名系统资源可用. 已由管理员占用时直接拒绝,
// 使首次安装失败的回滚也能安全区分本次新增的内容.
func platformPreflight(ctx context.Context, c Config) error {
	if runtime.GOOS != "linux" || runtime.GOARCH != "arm64" {
		return errors.New("该内核适用于 Linux ARM64 路由器")
	}
	if relayDigest() == "" {
		return errors.New("缺少内嵌 DNS 转发程序, 请使用完整构建包")
	}
	for _, f := range platformAssets() {
		if _, err := f.inspect(); err != nil {
			return err
		}
	}
	if _, err := platformLinks(c.Enabled); err != nil {
		return err
	}
	if err := firewallInclude(ctx, "probe"); err != nil {
		return err
	}
	st, err := os.Lstat(runDir)
	if err == nil {
		if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return ErrConflict
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return ErrConflict
	}
	if c.Version == "" {
		if err := checkPorts(ctx, servicePorts(c)...); err != nil {
			return err
		}
	}
	return probeRules(ctx, ipFull(ctx))
}

// 基础镜像自带的 BusyBox ip 可能缺少 rule 子命令. 首次安装时先核对防火墙,
// ip-full 就绪后再检查路由冲突, 此时事务仍处于准备阶段.
func probeRules(ctx context.Context, ipReady bool) error {
	data := networkProgram() + `
let old = query("/usr/sbin/nft -n list table inet capybara_proxy 2>/dev/null");
if (old != null && index(old,"chain cb_proxy_v1 ") < 0) exit(3);
let rules = query("/usr/sbin/nft -n list chain inet fw4 input");
if (rules == null) exit(1);
for (let line in split(rules,"\n")) if (index(line,inputComment) >= 0 && index(line,proxyMark)<0) exit(3);
`
	if ipReady {
		data += `
for (let ip in ["/sbin/ip -4","/sbin/ip -6"]) {
    let state = routeState(ip);
    if ((state.route || state.rule) && fs.readfile(runDir + "/routes") !== "v1") exit(3);
}
`
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-")
	cmd.Stdin = strings.NewReader(data)
	if err := cmd.Run(); err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) && failure.ExitCode() == 3 {
			return ErrConflict
		}
		return errFirewall
	}
	return nil
}
