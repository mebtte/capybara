package openwrt

import (
	"net"
	"strings"
)

type Device struct {
	MAC              string   `json:"mac"`
	Hostname         string   `json:"hostname"`
	Alias            string   `json:"alias,omitempty"` // 由卡皮巴拉按 MAC 补充, 独立于 DHCP 主机名.
	Online           bool     `json:"online"`
	LastSeen         int64    `json:"lastSeen,omitempty"`
	LastAddresses    []string `json:"lastAddresses,omitempty"`
	ProxyConfigured  bool     `json:"proxyConfigured,omitempty"`
	ProxyMode        string   `json:"proxyMode,omitempty"`
	ProxyRunning     *bool    `json:"proxyRunning,omitempty"`
	LimitConfigured  bool     `json:"limitConfigured,omitempty"`
	LimitActive      *bool    `json:"limitActive,omitempty"`
	ForgetRevision   string   `json:"forgetRevision,omitempty"`
	Addresses        []string `json:"addresses"`
	FixedIP          string   `json:"fixedIp,omitempty"`
	Connection       string   `json:"connection"`
	Interface        string   `json:"interface"`
	SSID             string   `json:"ssid"`
	Band             string   `json:"band,omitempty"`
	Signal           *int     `json:"signal"`
	ConnectedSeconds *uint64  `json:"connectedSeconds"`
	ObservedSeconds  *uint64  `json:"observedSeconds,omitempty"`

	// 清理时核对实际配置. 限速与黑名单详情通过各自的接口展示.
	LimitUpload   int  `json:"-"`
	LimitDownload int  `json:"-"`
	Blocked       bool `json:"blocked"`
	ConfigError   bool `json:"-"`

	// DHCP 覆盖显示名时保留原始识别结果, 包括尚未识别到名称的情况.
	autoName *string
}

// AutoHostname 用于记录连接历史, 人工名称始终从当前 DHCP 配置读取.
func (d Device) AutoHostname() string {
	if d.autoName != nil {
		return *d.autoName
	}
	return d.Hostname
}

// DeviceMAC 只接受冒号分隔的单播设备地址, 统一小写以合并不同来源的同一台设备.
func DeviceMAC(raw string) string {
	if len(raw) != 17 || raw[2] != ':' || raw == "00:00:00:00:00:00" {
		return ""
	}
	mac, err := net.ParseMAC(raw)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 {
		return ""
	}
	return strings.ToLower(raw)
}
