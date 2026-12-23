package proxy

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"golang.org/x/net/idna"
)

const nodeDNSServer = "127.0.2.1:19053"

// 订阅由 Mihomo 的 DIRECT 出口下载. 只为订阅主机添加精确策略,
// 节点连接使用专用解析器, 其它直连域名继续由 dnsmasq 处理.
func configureNodeDNS(dns coreMap, subscriptions []Subscription) error {
	servers := []string{nodeDNSServer}
	dns["proxy-server-nameserver"] = servers
	policy := make(map[string][]string)
	for _, sub := range subscriptions {
		u, err := parseSubscriptionURL(sub.URL)
		if err != nil {
			return err
		}
		if _, err := netip.ParseAddr(u.Hostname()); err == nil {
			continue
		}
		// 与 HTTP 客户端使用同一 IDNA 转换, 防止通配符或逗号扩展策略范围.
		host, err := idna.Lookup.ToASCII(u.Hostname())
		host = strings.TrimSuffix(host, ".")
		if err != nil || host == "" || strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
			return ErrInvalid
		}
		policy[host] = servers
	}
	if len(policy) > 0 {
		dns["nameserver-policy"] = policy
	}
	return nil
}

// 设备侧 DNS 由独立服务按来源和出口处理, 与内核自身的 DNS 配置分开.
func configureCoreDNS(main coreMap, c Config) error {
	local := []string{"127.0.0.1:53"}
	dns := coreMap{
		"enable": true, "ipv6": true, "enhanced-mode": "normal",
		"nameserver": local, "default-nameserver": local, "proxy-server-nameserver": local,
	}
	if c.NodeDNS != nil && c.NodeDNS.Enabled {
		if err := configureNodeDNS(dns, c.Subscriptions); err != nil {
			return err
		}
	}
	main["dns"] = dns

	egress := make(map[string]string)
	for _, d := range c.Devices {
		if (d.Mode == "smart" || d.Mode == "global") && c.hasOutlet(d.Target) {
			egress[d.Target] = ""
		}
	}
	main["x-dns-egress"] = egress
	if len(egress) == 0 {
		return nil
	}

	// 仅回环开放两条固定目标的 TCP 隧道. 独立子规则只允许已分配的出口源地址.
	main["listeners"] = []coreMap{
		dnsTunnel("cloudflare", 19054, "1.1.1.1:443"),
		dnsTunnel("google", 19055, "8.8.8.8:443"),
	}
	groups := main["proxy-groups"].([]coreMap)
	var rules []string
	// 用固定出口 ID 保持地址稳定, 排序保证摘要冲突时也按相同次序分配.
	assigned := make(map[string]bool)
	for _, id := range slices.Sorted(maps.Keys(egress)) {
		egress[id] = dnsSourceIP(id, assigned)
		assigned[egress[id]] = true
		target := id
		if n := c.group(id); n >= 0 {
			// 分组变空后, 设备恢复系统 DNS. 在服务同步状态前拒绝经直连访问代理上游.
			target = "dns-" + id
			g := c.Groups[n]
			g.ID = target
			groups = append(groups, localGroup(g, main["proxy-providers"].(coreMap), "REJECT"))
		}
		rules = append(rules, "SRC-IP-CIDR,"+egress[id]+"/32,"+target)
	}
	main["proxy-groups"] = groups
	main["sub-rules"].(coreMap)["dns-upstream"] = append(rules, "MATCH,REJECT")
	return nil
}

func dnsSourceIP(id string, assigned map[string]bool) string {
	sum := sha256.Sum256([]byte(id))
	for n := binary.BigEndian.Uint32(sum[:4]) >> 8; ; n++ {
		// 保留常用回环和广播地址. 地址已分配时顺延到下一项.
		if byte(n) < 2 || byte(n) == 255 {
			continue
		}
		ip := fmt.Sprintf("127.%d.%d.%d", byte(n>>16), byte(n>>8), byte(n))
		if !assigned[ip] {
			return ip
		}
	}
}

func dnsTunnel(name string, port int, target string) coreMap {
	return coreMap{
		"name": "dns-" + name, "type": "tunnel", "listen": "127.0.0.1", "port": port,
		"network": []string{"tcp"}, "target": target, "rule": "dns-upstream",
	}
}
