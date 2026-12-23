package dnsrules

import (
	"errors"
	"slices"
	"strings"
)

// dnsmasq 指令只提取本地应答所需的数据. 远端配置永远由本地规则模型重新生成.
func dnsmasqLine(rules []Rule, r Rule, line string) []Rule {
	key, value, ok := strings.Cut(line, "=/")
	last := strings.LastIndexByte(value, '/')
	if !ok || last <= 0 {
		return rules
	}
	domains, target := value[:last], value[last+1:]
	switch key {
	case "address":
		if target == "" || target == "#" {
			if r.Action == "map" {
				return rules
			}
		} else if !feedAddress(&r, target) {
			return rules
		}
	case "local", "server":
		if target != "" || r.Action == "map" {
			return rules
		}
	default:
		return rules
	}
	for name := range strings.SplitSeq(domains, "/") {
		r.Match = "suffix"
		if strings.HasPrefix(name, "*.") {
			r.Match, name = "subdomains", name[2:]
		} else {
			name = strings.TrimPrefix(name, ".")
		}
		rules = appendDomain(rules, r, name)
	}
	return rules
}

// 排序后就地去重, 同名放行优先. 同一 IP 映射的 A 和 AAAA 合并为单条规则.
// 同一地址族给出不同地址时由用户核对, 防止文件行顺序决定流量去向.
func mergeFeed(rules []Rule) ([]Rule, error) {
	slices.SortFunc(rules, func(a, b Rule) int {
		if a.Name == b.Name {
			return strings.Compare(a.Match, b.Match)
		}
		return strings.Compare(a.Name, b.Name)
	})
	out := rules[:0]
	for _, r := range rules {
		if len(out) == 0 || out[len(out)-1].Name != r.Name || out[len(out)-1].Match != r.Match {
			out = append(out, r)
			continue
		}
		prev := &out[len(out)-1]
		if r.Action == "allow" {
			*prev = r
			continue
		}
		if r.Action != "map" {
			continue
		}
		if r.IPv4 != "" && prev.IPv4 != "" && r.IPv4 != prev.IPv4 ||
			r.IPv6 != "" && prev.IPv6 != "" && r.IPv6 != prev.IPv6 {
			return nil, errors.New("订阅中存在同一域名的多个 IPv4 或 IPv6 地址, 请核对后重试")
		}
		if r.IPv4 != "" {
			prev.IPv4 = r.IPv4
		}
		if r.IPv6 != "" {
			prev.IPv6 = r.IPv6
		}
	}
	clear(rules[len(out):])
	return out, nil
}
