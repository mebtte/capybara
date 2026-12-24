// Package runtime 提供由 procd 独立托管的 DoH 服务和探测脚本.
package runtime

import (
	_ "embed"
	"strings"

	"capybara/internal/layout"
)

//go:embed assets/service
var serviceTemplate string

//go:embed assets/probe.uc
var probe string

//go:embed assets/upstream.uc
var upstream string

//go:embed assets/monitor.uc
var monitorTemplate string

var (
	service = strings.ReplaceAll(serviceTemplate, "@doh@", layout.DoH)
	monitor = strings.ReplaceAll(monitorTemplate, "@doh@", layout.DoH)
)

// 探测和上游切换在部署时合成同一脚本, 便于完整校验和回滚.
var Assets = map[string]string{
	"/etc/init.d/capybara-doh": service,
	layout.DoH + "/monitor.uc": probe + upstream + monitor,
}
