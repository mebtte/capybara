// Package runtime 提供由 procd 独立托管的 DoH 服务和探测脚本.
package runtime

import _ "embed"

//go:embed assets/service
var service string

//go:embed assets/probe.uc
var probe string

//go:embed assets/upstream.uc
var upstream string

//go:embed assets/monitor.uc
var monitor string

// 探测和上游切换在部署时合成同一脚本, 便于完整校验和回滚.
var Assets = map[string]string{
	"/etc/init.d/capybara-doh":     service,
	"/opt/capybara-doh/monitor.uc": probe + upstream + monitor,
}
