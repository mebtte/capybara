package proxy

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
)

// 节点和订阅自身的域名由系统解析. 设备侧 DNS 由独立服务按来源和出口处理,
// Mihomo 只接收真实目标 IP, 避免跨出口共用反向域名映射.
func configureCoreDNS(main coreMap, c Config) {
	local := []string{"127.0.0.1:53"}
	main["dns"] = coreMap{
		"enable": true, "ipv6": true, "enhanced-mode": "normal",
		"nameserver": local, "default-nameserver": local, "proxy-server-nameserver": local,
	}

	egress := make(map[string]string)
	for _, d := range c.Devices {
		if (d.Mode == "smart" || d.Mode == "global") && c.hasOutlet(d.Target) {
			egress[d.Target] = ""
		}
	}
	main["x-dns-egress"] = egress
	if len(egress) == 0 {
		return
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
