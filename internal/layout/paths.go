// Package layout 统一安装, 数据迁移和在线更新使用的 OpenWrt 路径.
package layout

import (
	"os"
	"syscall"
)

const (
	Dir      = "/opt/capybara"
	Program  = Dir + "/capybara"
	Script   = Dir + "/init.d/capybara"
	Data     = Dir + "/data"
	Hooks    = Dir + "/hooks"
	Proxy    = Dir + "/proxy"
	DNS      = Dir + "/dns"
	DoH      = Dir + "/doh"
	Bin      = "/usr/bin/capybara"
	Init     = "/etc/init.d/capybara"
	DataLink = "/etc/capybara"

	LegacyProxy = "/opt/capybara-proxy"
	LegacyDNS   = "/opt/capybara-dns"
	LegacyDoH   = "/opt/capybara-doh"
)

// 以 root 运行的程序和脚本仅使用当前用户持有且写权限受限的真实目录.
func TrustedDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && info.Mode().Perm()&0022 == 0 &&
		info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}
