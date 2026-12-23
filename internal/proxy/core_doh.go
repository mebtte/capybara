package proxy

import "capybara/internal/doh"

const dohListener = "system-doh"

func hasDoHOutlets(c Config) bool {
	return c.Enabled && c.Relay != "" && (len(c.Subscriptions) > 0 || len(c.Groups) > 0)
}

// 系统 DoH 与设备分流共用拒绝空组的 DNS 出口. 每个出口单独认证,
// IN-USER 只依据认证结果分派, 服务商域名交给代理节点解析.
func configureSystemDoH(main coreMap, c Config) error {
	if !hasDoHOutlets(c) {
		return nil
	}
	if c.Secret == "" {
		return ErrInvalid
	}
	var users []coreMap
	var rules []string
	add := func(id, target string) {
		user := doh.ProxyURL(c.Secret, id).User
		password, _ := user.Password()
		users = append(users, coreMap{"username": user.Username(), "password": password})
		rules = append(rules, "IN-USER,"+id+","+target)
	}
	for _, s := range c.Subscriptions {
		add(s.ID, s.ID)
	}
	egress := main["x-dns-egress"].(map[string]string)
	groups := main["proxy-groups"].([]coreMap)
	for _, g := range c.Groups {
		id := g.ID
		g.ID = "dns-" + id
		if _, exists := egress[id]; !exists {
			groups = append(groups, localGroup(g, main["proxy-providers"].(coreMap), "REJECT"))
		}
		add(id, g.ID)
	}
	main["proxy-groups"] = groups
	listeners, _ := main["listeners"].([]coreMap)
	main["listeners"] = append(listeners, coreMap{
		"name": dohListener, "type": "http", "listen": "127.0.0.1", "port": doh.ProxyPort,
		"users": users, "rule": dohListener,
	})
	main["sub-rules"].(coreMap)[dohListener] = append(rules, "MATCH,REJECT")
	return nil
}
