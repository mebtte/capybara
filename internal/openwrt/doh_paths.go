package openwrt

import (
	"errors"
	"os"
	"path/filepath"

	"capybara/internal/doh"
	"capybara/internal/layout"
)

const (
	dohDir     = layout.DoH
	dohFile    = dohDir + "/config.json"
	dohJournal = dohDir + "/transaction.json"
	dohService = "/etc/init.d/capybara-doh"
	dohKeep    = "/lib/upgrade/keep.d/capybara-doh"
	dohBinary  = "/usr/sbin/https-dns-proxy"
	dohStock   = "/etc/init.d/https-dns-proxy"
	dohHealth  = "/var/run/capybara-doh/health.json"
)

func (c *Client) dohPath(path string) string { return filepath.Join(c.dohRoot, path) }

// 与安装目录迁移共用临时故障分类, 由 DoH 恢复任务重试磁盘和设备故障.
func dohLayoutError(err error) error {
	if errors.Is(migrationError(err), ErrMigrationConflict) {
		return doh.ErrConflict
	}
	return doh.ErrConfig
}

// 系统入口只接受旧版普通文件和指向受管脚本的链接. 数据始终读写实际目录.
func (c *Client) dohStoragePath(name string) (string, error) {
	switch name {
	case dohFile, dohJournal, dohMonitor:
		if err := layout.CheckService(c.dohRoot, dohDir); err != nil {
			return "", dohLayoutError(err)
		}
	case dohService:
		path, err := layout.AssetPath(c.dohRoot, name)
		if err != nil {
			return "", dohLayoutError(err)
		}
		return path, nil
	}
	return c.dohPath(name), nil
}

const (
	dohStartLink = "/etc/rc.d/S18capybara-doh"
	dohStopLink  = "/etc/rc.d/K90capybara-doh"
)

// rc.common 的 enable/disable 会替换同名文件, 所以要先核对已有链接指向的脚本.
func (c *Client) dohLinks() (int, error) {
	links, err := filepath.Glob(c.dohPath("/etc/rc.d/[SK]??capybara-doh"))
	if err != nil {
		return 0, doh.ErrConfig
	}
	for _, name := range links {
		target, err := os.Readlink(name)
		if err != nil || name != c.dohPath(dohStartLink) && name != c.dohPath(dohStopLink) ||
			target != "../init.d/capybara-doh" && target != dohService {
			return 0, doh.ErrConflict
		}
	}
	return len(links), nil
}
