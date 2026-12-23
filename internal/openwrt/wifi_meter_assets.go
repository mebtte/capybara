package openwrt

import _ "embed"

//go:embed wifimeter/network.uc
var wifiMeterNetwork string

//go:embed wifimeter/rules.uc
var wifiMeterRules string

//go:embed wifimeter/apply.uc
var wifiMeterApply string

// 接口事件和防火墙重载使用同一份程序, 系统独立维护热点计数.
var wifiMeterProgram = wifiMeterNetwork + wifiMeterRules + wifiMeterApply
