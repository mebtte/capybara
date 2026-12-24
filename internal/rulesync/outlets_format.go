package rulesync

import (
	"encoding/json"

	"capybara/internal/proxy"
)

func encodeOutlets(rows []item) ([]byte, error) {
	if err := validateOutlets(rows); err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Version int `json:"version"`
		proxy.SyncOutlets
	}{formatVersion, outletValues(rows)})
}

// 两个列表都须显式提交, 包括空数组. 订阅地址和认证信息仅在订阅记录中交换.
func decodeOutlets(data []byte) ([]item, error) {
	var version int
	var subs, groups []json.RawMessage
	if !fields(data, map[string]any{"version": &version, "subscriptions": &subs, "groups": &groups}) ||
		version != formatVersion || subs == nil || groups == nil || len(subs) > 32 || len(groups) > 64 {
		return nil, errFormat
	}
	var rows proxy.SyncOutlets
	for _, raw := range subs {
		var sub proxy.SyncSubscription
		var auto *bool
		var hours *int
		if !fields(raw, map[string]any{
			"id": &sub.ID, "name": &sub.Name, "url": &sub.URL, "autoUpdate": &auto, "updateHours": &hours,
		}) || auto == nil || hours == nil {
			return nil, errFormat
		}
		sub.AutoUpdate, sub.UpdateHours = *auto, *hours
		rows.Subscriptions = append(rows.Subscriptions, sub)
	}
	for _, raw := range groups {
		var group proxy.SyncGroup
		var members []json.RawMessage
		if !fields(raw, map[string]any{
			"id": &group.ID, "name": &group.Name, "strategy": &group.Strategy, "members": &members,
		}) || members == nil || len(members) > 256 {
			return nil, errFormat
		}
		group.Members = make([]proxy.Member, len(members))
		for i, member := range members {
			if !decodeMember(member, &group.Members[i]) {
				return nil, errFormat
			}
		}
		rows.Groups = append(rows.Groups, group)
	}
	out := outletRows(rows)
	return out, validateOutlets(out)
}

// “全部节点”和指定节点是互斥的两种来源. 缺失成员名时要求明确选中全部节点.
func decodeMember(raw []byte, m *proxy.Member) bool {
	if fields(raw, map[string]any{"subscription": &m.Subscription, "node": &m.Node}) {
		return m.Node != ""
	}
	return fields(raw, map[string]any{"subscription": &m.Subscription, "all": &m.All}) && m.All
}
