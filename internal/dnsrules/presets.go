package dnsrules

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 预置 ID 固定, 只在本机保存启用状态, 出口和更新周期. 每次返回独立副本供编辑.
func Presets() []Subscription {
	return []Subscription{
		{ID: "anti-ad", Name: "anti-AD", URL: "https://anti-ad.net/domains.txt", Format: "domains", Action: "block", Preset: true, UpdateHours: 24},
		{ID: "adrules", Name: "AdRules", URL: "https://adrules.top/dns.txt", Format: "adguard", Action: "block", Preset: true, UpdateHours: 24},
		{ID: "hagezi-light", Name: "HaGeZi Light", URL: "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/light.txt", Format: "adguard", Action: "block", Preset: true, UpdateHours: 24},
		{ID: "adguard-dns", Name: "AdGuard DNS Filter", URL: "https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt", Format: "adguard", Action: "block", Preset: true, UpdateHours: 24},
		{ID: "adblock-dns-lite", Name: "AdBlock DNS Lite", URL: "https://cdn.jsdelivr.net/gh/217heidai/adblockfilters@dist/adblockdnslite.txt", Format: "adguard", Action: "block", Preset: true, UpdateHours: 24},
		{ID: "oisd-small", Name: "oisd Small", URL: "https://small.oisd.nl/", Format: "adguard", Action: "block", Preset: true, UpdateHours: 24},
		{ID: "hagezi-pro", Name: "HaGeZi Pro", URL: "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/pro.txt", Format: "adguard", Action: "block", Preset: true, UpdateHours: 24},
	}
}

var feedTarget = regexp.MustCompile("^[sg][0-9a-f]{16}$")

func ValidateSubscription(s Subscription) error {
	if s.Name == "" || s.Name != strings.TrimSpace(s.Name) || !utf8.ValidString(s.Name) ||
		utf8.RuneCountInString(s.Name) > 64 || strings.IndexFunc(s.Name, unicode.IsControl) >= 0 {
		return errors.New("请填写 1-64 个字符的订阅名称")
	}
	if !validFeedURL(s.URL) {
		return errors.New("请填写公开的 HTTP 或 HTTPS 订阅地址, 使用无账号密码的链接")
	}
	if s.Target != "" && !feedTarget.MatchString(s.Target) {
		return errFeedTarget
	}
	switch s.UpdateHours {
	case 0, 1, 12, 24:
	default:
		return errors.New("请选择手动更新或每 1, 12, 24 小时更新")
	}
	switch s.Format {
	case "auto", "domains", "hosts", "adguard", "dnsmasq":
	default:
		return errors.New("请检查域名规则订阅格式")
	}
	switch s.Action {
	case "map":
		if s.Format != "auto" && s.Format != "hosts" && s.Format != "dnsmasq" {
			return errors.New("IP 映射订阅请使用 Hosts, dnsmasq 或自动识别")
		}
	case "allow", "block":
	default:
		return errors.New("请检查订阅的处理方式")
	}
	for _, p := range Presets() {
		if s.ID == p.ID {
			if !s.Preset || s.Name != p.Name || s.URL != p.URL || s.Format != p.Format || s.Action != p.Action {
				return errors.New("请核对预置订阅的名称, 地址和规则类型")
			}
			return nil
		}
	}
	if s.Preset {
		return errors.New("请核对预置订阅")
	}
	return nil
}
