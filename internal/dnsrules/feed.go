package dnsrules

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"strings"
)

// 只处理声明的格式. 自动识别按行判断, 便于在同一列表组合域名和放行例外.
func parseFeed(ctx context.Context, body io.Reader, format, action string) ([]Rule, int, error) {
	// 先完整读取有限大小的文件, 遇到截断时保留上次有效版本.
	raw, err := io.ReadAll(io.LimitReader(body, maxFeedBytes+1))
	if err != nil {
		return nil, 0, errors.New("读取订阅失败, 请检查网络和规则文件")
	}
	if len(raw) > maxFeedBytes {
		return nil, 0, errFeedSize
	}
	// 提前按行数分配, 域名子串共用只读文本. 避免大型订阅多轮扩容同时保留两份规则.
	text := string(raw)
	rules := make([]Rule, 0, min(strings.Count(text, "\n")+1, MaxRecords+1))
	skipped := 0
	for row := range strings.SplitSeq(text, "\n") {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if len(row) >= 64<<10 {
			return nil, 0, errors.New("请将单行规则长度控制在 64 KiB 以内")
		}
		line := strings.TrimSpace(strings.TrimPrefix(row, "\ufeff"))
		if line == "" || line[0] == '#' || line[0] == '!' || strings.HasPrefix(line, "[Adblock") {
			continue
		}
		if strings.ContainsRune(line, 0) || line[0] == '<' {
			return nil, 0, errors.New("请检查订阅文件是否为纯文本域名规则")
		}
		before := len(rules)
		rules = feedLine(rules, line, format, action)
		if len(rules) == before {
			skipped++
		}
		if len(rules) > MaxRecords {
			return nil, 0, errors.New("订阅规则过多, 请选择精简版规则")
		}
	}
	if len(rules) == 0 {
		return nil, skipped, errors.New("订阅中没有可用规则, 请核对格式和处理方式")
	}
	result, err := mergeFeed(rules)
	return result, skipped, err
}

func feedLine(rules []Rule, line, format, action string) []Rule {
	// Hosts 和纯域名行只接受空白分隔的注释, 保留 dnsmasq 的 /# 参数.
	// 同时避免将浏览器隐藏元素的 example.com##.ad 误读成整站拦截.
	if before, _, ok := strings.Cut(line, "#"); ok && strings.TrimRight(before, " \t") != before {
		line = strings.TrimRight(before, " \t")
	}
	if format == "auto" {
		switch {
		case strings.HasPrefix(line, "||"), strings.HasPrefix(line, "@@"):
			format = "adguard"
		case strings.ContainsRune(line, '='):
			format = "dnsmasq"
		case strings.ContainsAny(line, " \t"):
			format = "hosts"
		default:
			format = "domains"
		}
	}
	r := Rule{Enabled: true, Match: "exact", Action: action}
	switch format {
	case "hosts":
		parts := strings.Fields(line)
		if len(parts) < 2 || !feedAddress(&r, parts[0]) {
			return rules
		}
		for _, host := range parts[1:] {
			rules = appendDomain(rules, r, host)
		}
		return rules
	case "dnsmasq":
		return dnsmasqLine(rules, r, line)
	case "adguard":
		// 仅接收完整的 DNS 域名语法. 带位置, URL 路径或修饰符的规则保持原边界.
		if action == "map" {
			return rules
		}
		if strings.HasPrefix(line, "@@||") {
			line, r.Action = line[2:], "allow"
		}
		if strings.HasPrefix(line, "||") && strings.HasSuffix(line, "^") {
			line, r.Match = line[2:len(line)-1], "suffix"
		}
	case "domains":
		if action == "map" {
			return rules
		}
	default:
		return rules
	}
	return appendDomain(rules, r, line)
}

// 订阅仅匹配完整域名, 避免单个顶级域名影响整片公网或覆盖本机短名称.
func appendDomain(rules []Rule, r Rule, raw string) []Rule {
	name, err := NormalizeName(raw)
	if err == nil && strings.Contains(name, ".") {
		r.Name = name
		rules = append(rules, r)
	}
	return rules
}

// 普通拦截和放行订阅只使用名称. 只有显式选择 IP 映射才保存远端指定的地址.
func feedAddress(r *Rule, raw string) bool {
	ip, err := netip.ParseAddr(raw)
	if err != nil || ip.Zone() != "" || ip.Is4In6() {
		return false
	}
	if r.Action == "map" {
		if ip.Is4() {
			r.IPv4 = ip.String()
		} else {
			r.IPv6 = ip.String()
		}
	}
	return true
}
