package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"capybara/internal/doh"
)

const stockConfig = "/etc/config/https-dns-proxy"

// 首次安装 opkg 包时 postinst 会自动启动服务. 提前提供空实例配置, 关闭改写
// dnsmasq、强制 DNS 和防火墙规则. apk 还可跳过包的启动脚本.
const neutralDoH = `config main 'config'
 option dnsmasq_config_update ' '
 option force_dns '0'
 option notrack_dns '0'
 option canary_domains_icloud '0'
 option canary_domains_mozilla '0'
 option heartbeat_domain '-'
`

func (c *Client) dohRun(ctx context.Context, path string, args ...string) error {
	limit := 10 * time.Second
	if path == "/usr/bin/apk" || path == "/bin/opkg" {
		limit = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return c.run(exec.CommandContext(ctx, path, args...))
}

func (c *Client) dohMissing() []string {
	var packages []string
	if c.nlbwExecutable(dohBinary) != nil {
		packages = append(packages, "https-dns-proxy")
	}
	if _, err := c.stat("/usr/lib/ucode/socket.so"); err != nil {
		packages = append(packages, "ucode-mod-socket")
	}
	if _, err := c.stat("/etc/ssl/certs/ca-certificates.crt"); err != nil {
		packages = append(packages, "ca-bundle")
	}
	return packages
}

func (c *Client) dohStockActive(ctx context.Context) bool {
	if c.nlbwExecutable(dohStock) != nil {
		return false
	}
	return c.dohRun(ctx, dohStock, "enabled") == nil || c.dohRun(ctx, dohStock, "running") == nil
}

func (c *Client) installDoH(ctx context.Context, missing []string) error {
	if len(missing) == 0 {
		return doh.ErrChanged
	}
	fresh := c.nlbwExecutable(dohBinary) != nil
	if fresh {
		body, err := c.dohRead(stockConfig)
		if err != nil || body != "" && body != neutralDoH {
			return doh.ErrConflict
		}
		if body == "" {
			if err := installManagedFile(c.dohPath(stockConfig), neutralDoH); err != nil {
				return doh.ErrInstall
			}
		}
	}
	const apk, opkg = "/usr/bin/apk", "/bin/opkg"
	switch {
	case c.nlbwExecutable(apk) == nil:
		// 参数只来自已知组件. 单独安装依赖, 保留它们正常的安装脚本.
		var deps []string
		for _, p := range missing {
			if p != "https-dns-proxy" {
				deps = append(deps, p)
			}
		}
		if len(deps) > 0 && c.dohRun(ctx, apk, append([]string{"add"}, deps...)...) != nil {
			return doh.ErrInstall
		}
		if fresh && c.dohRun(ctx, apk, "add", "--scripts=no", "https-dns-proxy") != nil {
			return doh.ErrInstall
		}
	case c.nlbwExecutable(opkg) == nil:
		if c.dohRun(ctx, opkg, "update") != nil || c.dohRun(ctx, opkg, append([]string{"install"}, missing...)...) != nil {
			return doh.ErrInstall
		}
	default:
		return doh.ErrInstall
	}
	if len(c.dohMissing()) > 0 {
		return doh.ErrInstall
	}
	return c.finishStockDoH(ctx, fresh)
}

// 只处理本次安装的空白服务. 管理员已有的服务和软件包配置保持原状.
func (c *Client) finishStockDoH(ctx context.Context, fresh bool) error {
	if !fresh {
		return nil
	}
	body, err := c.dohRead(stockConfig)
	if err != nil || body != "" && body != neutralDoH {
		return doh.ErrConflict
	}
	if _, err := c.stat(dohBinary); errors.Is(err, os.ErrNotExist) {
		if body == neutralDoH {
			if err := os.Remove(c.dohPath(stockConfig)); err != nil {
				return doh.ErrConfig
			}
			return syncConfigDir(filepath.Dir(c.dohPath(stockConfig)))
		}
		return nil
	}
	if body == "" {
		return doh.ErrConflict
	}
	if c.dohStockActive(ctx) {
		if c.dohRun(ctx, dohStock, "stop") != nil || c.dohRun(ctx, dohStock, "disable") != nil || c.dohStockActive(ctx) {
			return doh.ErrInstall
		}
	}
	return nil
}
