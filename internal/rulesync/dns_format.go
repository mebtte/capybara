package rulesync

import (
	"encoding/json"

	"capybara/internal/dnsrules"
	"capybara/internal/webdav"
)

// 远端订阅按白名单显式编码, 代理目标, 预置状态和规则缓存仅保存在路由器本机.
type feedDefinition struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Format      string `json:"format"`
	Action      string `json:"action"`
	Enabled     bool   `json:"enabled"`
	UpdateHours int    `json:"updateHours"`
}

func (j Job) encodeDNS(rows []item) ([]byte, error) {
	if err := j.validateDNS(rows); err != nil {
		return nil, err
	}
	if j.resource != webdav.Subscriptions {
		return json.MarshalIndent(map[string]any{"version": 2, "rules": dnsValues(rows)}, "", "  ")
	}
	defs := []feedDefinition{}
	for _, s := range feedValues(rows) {
		defs = append(defs, feedDefinition{s.ID, s.Name, s.URL, s.Format, s.Action, s.Enabled, s.UpdateHours})
	}
	return json.MarshalIndent(map[string]any{"version": 1, "subscriptions": defs}, "", "  ")
}

func (j Job) decodeDNS(data []byte) ([]item, error) {
	var version int
	var entries []json.RawMessage
	key, expected, limit := "rules", 2, 256
	if j.resource == webdav.Subscriptions {
		key, expected, limit = "subscriptions", 1, 32
	}
	if !fields(data, map[string]any{"version": &version, key: &entries}) || version != expected || entries == nil || len(entries) > limit {
		return nil, errFormat
	}
	rules := []dnsrules.Rule{}
	feeds := []dnsrules.Subscription{}
	for _, raw := range entries {
		var enabled *bool
		if j.resource == webdav.Subscriptions {
			var f dnsrules.Subscription
			var hours *int
			if !fields(raw, map[string]any{"id": &f.ID, "name": &f.Name, "url": &f.URL, "action": &f.Action, "format": &f.Format, "enabled": &enabled, "updateHours": &hours}) || enabled == nil || hours == nil {
				return nil, errFormat
			}
			f.Enabled, f.UpdateHours = *enabled, *hours
			feeds = append(feeds, f)
		} else {
			var r dnsrules.Rule
			if !fields(raw, map[string]any{"name": &r.Name, "match": &r.Match, "action": &r.Action, "ipv4": &r.IPv4, "ipv6": &r.IPv6, "remark": &r.Remark, "enabled": &enabled}) || enabled == nil {
				return nil, errFormat
			}
			r.Enabled = *enabled
			rules = append(rules, r)
		}
	}
	rows := dnsRows(rules)
	if j.resource == webdav.Subscriptions {
		rows = feedRows(feeds)
	}
	return rows, j.validateDNS(rows)
}
