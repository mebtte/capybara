// Package dnsrules 提供面板和独立 DNS 转发器共用的规则格式和域名匹配.
package dnsrules

import (
	"errors"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Rule struct {
	Name    string `json:"name"`
	Match   string `json:"match"`
	Action  string `json:"action"`
	IPv4    string `json:"ipv4"`
	IPv6    string `json:"ipv6"`
	Remark  string `json:"remark"`
	Enabled bool   `json:"enabled"`
}

type Subscription struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Format      string `json:"format"`
	Action      string `json:"action"`
	Target      string `json:"target"`
	Enabled     bool   `json:"enabled"`
	Preset      bool   `json:"preset"`
	UpdateHours int    `json:"updateHours"`
}

var ErrRule = errors.New("请核对域名, 匹配方式, 处理方式和 IP 地址")

func NormalizeName(s string) (string, error) {
	s = strings.ToLower(strings.TrimSuffix(s, "."))
	if len(s) == 0 || len(s) > 253 {
		return "", ErrRule
	}
	for label := range strings.SplitSeq(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrRule
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", ErrRule
			}
		}
	}
	if strings.Trim(s[strings.LastIndexByte(s, '.')+1:], "0123456789") == "" {
		return "", ErrRule
	}
	return s, nil
}

func Normalize(r Rule) (Rule, error) {
	name, err := NormalizeName(r.Name)
	if err != nil || (r.Match != "exact" && r.Match != "suffix" && r.Match != "subdomains") {
		return Rule{}, ErrRule
	}
	r.Name = name
	r.Remark = strings.TrimSpace(r.Remark)
	if !utf8.ValidString(r.Remark) || utf8.RuneCountInString(r.Remark) > 128 || strings.IndexFunc(r.Remark, unicode.IsControl) >= 0 {
		return Rule{}, ErrRule
	}
	switch r.Action {
	case "allow", "block":
		if r.IPv4 != "" || r.IPv6 != "" {
			return Rule{}, ErrRule
		}
	case "map":
		if r.IPv4 == "" && r.IPv6 == "" {
			return Rule{}, ErrRule
		}
		for _, p := range []*string{&r.IPv4, &r.IPv6} {
			if *p == "" {
				continue
			}
			a, err := netip.ParseAddr(*p)
			if err != nil || a.Is4In6() || a.Zone() != "" || a.Is4() != (p == &r.IPv4) {
				return Rule{}, ErrRule
			}
			*p = a.String()
		}
	default:
		return Rule{}, ErrRule
	}
	return r, nil
}

func NormalizeRules(rows []Rule) ([]Rule, error) {
	if rows == nil || len(rows) > 256 {
		return nil, ErrRule
	}
	out := make([]Rule, 0, len(rows))
	keys := map[string]bool{}
	n := 0
	for _, r := range rows {
		v, err := Normalize(r)
		if err != nil {
			return nil, err
		}
		k := v.Match + ":" + v.Name
		if keys[k] {
			return nil, errors.New("同一域名和匹配方式只能配置一条规则")
		}
		keys[k] = true
		if v.Enabled && v.Match == "exact" && v.Action == "map" {
			if v.IPv4 != "" {
				n++
			}
			if v.IPv6 != "" {
				n++
			}
		}
		out = append(out, v)
	}
	if n > 256 {
		return nil, errors.New("已启用的精确映射最多可包含 256 个 IP 地址")
	}
	return out, nil
}
