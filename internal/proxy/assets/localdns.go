// Package assets 让两种独立 DNS 服务复用同一套本地域检测逻辑.
package assets

import _ "embed"

//go:embed localdns.uc
var LocalDNS string
