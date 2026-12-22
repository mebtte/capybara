// Package doh 保存加密 DNS 服务的公开配置和诊断结果.
package doh

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrChanged  = errors.New("doh: configuration changed")
	ErrInvalid  = errors.New("doh: invalid configuration")
	ErrConflict = errors.New("doh: conflicting system settings")
	ErrPending  = errors.New("doh: pending UCI changes")
	ErrRecovery = errors.New("doh: unfinished transaction")
	ErrInstall  = errors.New("doh: package installation failed")
	ErrConfig   = errors.New("doh: configuration unavailable")
	ErrStart    = errors.New("doh: service unavailable")
	ErrProbe    = errors.New("doh: upstream verification failed")
)

type Provider struct {
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Bootstrap []string `json:"bootstrap"`
}

type Config struct {
	Enabled   bool       `json:"enabled"`
	Fallback  bool       `json:"fallback"`
	Strategy  string     `json:"strategy"`
	Providers []Provider `json:"providers"`
}

type Command struct {
	Action   string `json:"action"`
	Revision string `json:"revision"`
	Config   Config `json:"config"`
}

type TestRequest struct {
	Providers []Provider `json:"providers"`
	Domain    string     `json:"domain,omitempty"`
}

type Status struct {
	Revision string  `json:"revision"`
	State    string  `json:"state"`
	Config   Config  `json:"config"`
	Health   *Health `json:"health,omitempty"`
}

type Health struct {
	Generation string   `json:"generation,omitempty"`
	State      string   `json:"state"`
	CheckedAt  int64    `json:"checkedAt"`
	ChangedAt  int64    `json:"changedAt"`
	Results    []Result `json:"results"`
}

type Result struct {
	LatencyMs int      `json:"latencyMs"`
	Reason    string   `json:"reason"`
	Addresses []string `json:"addresses,omitempty"`
	Queries   *uint64  `json:"queries,omitempty"`
	Errors    *uint64  `json:"errors,omitempty"`
}

// 首次配置预填所有预设并开启回退. 每份草稿独立持有服务商和引导地址.
func Default() Config {
	return Config{Fallback: true, Strategy: "auto", Providers: []Provider{
		{"阿里 DNS", "https://dns.alidns.com/dns-query", []string{"223.5.5.5", "223.6.6.6"}},
		{"腾讯 DNSPod", "https://doh.pub/dns-query", []string{"119.29.29.29"}},
		{"360 安全 DNS", "https://doh.360.cn/dns-query", []string{"101.226.4.6", "218.30.118.6"}},
		{"Cloudflare", "https://cloudflare-dns.com/dns-query", []string{"1.1.1.1", "1.0.0.1"}},
		{"Google", "https://dns.google/dns-query", []string{"8.8.8.8", "8.8.4.4"}},
		{"Quad9", "https://dns.quad9.net/dns-query", []string{"9.9.9.9", "149.112.112.112"}},
		{"AdGuard DNS", "https://dns.adguard-dns.com/dns-query", []string{"94.140.14.14", "94.140.15.15"}},
	}}
}

var (
	revision = regexp.MustCompile("^[a-f0-9]{32}$")
	label    = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")
)

func domainName(s string) bool {
	parts := strings.Split(s, ".")
	if len(s) > 253 || len(parts) < 2 || strings.Trim(parts[len(parts)-1], "0123456789") == "" {
		return false
	}
	for _, part := range parts {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}

func public(ip netip.Addr) bool {
	return ip.Zone() == "" && !ip.Is4In6() && ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && !netip.MustParsePrefix("0.0.0.0/8").Contains(ip)
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || !strings.HasPrefix(raw, "https://") || u.User != nil || strings.ContainsAny(raw, "#\\") ||
		strings.IndexFunc(raw, unicode.IsSpace) >= 0 || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return false
		}
	}
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil {
		return public(addr)
	}
	return domainName(u.Hostname())
}

func validProviders(list []Provider) bool {
	if len(list) < 1 || len(list) > 8 {
		return false
	}
	names, urls := map[string]bool{}, map[string]bool{}
	for _, p := range list {
		name := strings.ToLower(p.Name)
		if name == "" || strings.TrimSpace(name) != name || utf8.RuneCountInString(name) > 40 ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || names[name] || urls[p.URL] || !validURL(p.URL) ||
			len(p.Bootstrap) < 1 || len(p.Bootstrap) > 4 {
			return false
		}
		names[name], urls[p.URL] = true, true
		seen := map[netip.Addr]bool{}
		for _, raw := range p.Bootstrap {
			ip, err := netip.ParseAddr(raw)
			if err != nil || !public(ip) || seen[ip] {
				return false
			}
			seen[ip] = true
		}
	}
	return true
}

func (c Config) Valid() bool {
	return (c.Strategy == "auto" || c.Strategy == "ordered" || c.Strategy == "parallel") && validProviders(c.Providers)
}

func (c Command) Valid() bool {
	if !revision.MatchString(c.Revision) || !c.Config.Valid() {
		return false
	}
	switch c.Action {
	case "install", "repair":
		return c.Config.Enabled
	case "disable":
		return !c.Config.Enabled
	case "apply":
		return true
	}
	return false
}

func (r TestRequest) Valid() bool {
	return validProviders(r.Providers) && (r.Domain == "" || domainName(strings.TrimSuffix(r.Domain, ".")))
}
