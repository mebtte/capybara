package openwrt

import (
	"os"
	"path/filepath"

	"capybara/internal/doh"
)

const (
	dohDir     = "/opt/capybara-doh"
	dohFile    = dohDir + "/config.json"
	dohJournal = dohDir + "/transaction.json"
	dohService = "/etc/init.d/capybara-doh"
	dohKeep    = "/lib/upgrade/keep.d/capybara-doh"
	dohBinary  = "/usr/sbin/https-dns-proxy"
	dohStock   = "/etc/init.d/https-dns-proxy"
	dohHealth  = "/var/run/capybara-doh/health.json"
)

func (c *Client) dohPath(path string) string { return filepath.Join(c.dohRoot, path) }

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
