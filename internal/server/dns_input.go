package server

import (
	"bytes"
	"encoding/json"
	"net/http"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

type dnsCommand struct {
	Action, Revision, ID string
	IDs                  []string
	Preset               bool
	Subscription         dnsrules.Subscription
	Rules                []dnsrules.Rule
}

// 仅 "更新全部" 接受显式空 ID, 仅空数组可清空规则. 逐层拒绝遗漏或重复字段.
func readDNSCommand(w http.ResponseWriter, r *http.Request) (dnsCommand, bool) {
	var c dnsCommand
	var id *string
	var preset *bool
	var rules []json.RawMessage
	var sub json.RawMessage
	if !readObject(w, r, 384<<10, map[string]any{
		"action": &c.Action, "revision": &c.Revision, "id": &optionalField{&id}, "rules": &optionalField{&rules}, "subscription": &optionalField{&sub},
		"ids": &optionalField{&c.IDs}, "preset": &optionalField{&preset},
	}) {
		return c, false
	}
	fail := func() (dnsCommand, bool) { dnsError(w, dnsrules.ErrRule); return c, false }
	if !openwrt.ValidRevision(c.Revision) || c.Action != "reorder" && (c.IDs != nil || preset != nil) {
		return fail()
	}
	switch c.Action {
	case "reorder":
		if id != nil || rules != nil || sub != nil || preset == nil || len(c.IDs) == 0 || len(c.IDs) > 32 {
			return fail()
		}
		c.Preset = *preset
	case "update", "delete":
		if id == nil || rules != nil || sub != nil || (c.Action == "delete" && *id == "") {
			return fail()
		}
		c.ID, c.Subscription.ID = *id, *id
	case "save":
		if id != nil || rules != nil || sub == nil {
			return fail()
		}
		s := &c.Subscription
		if !dnsFields(sub, map[string]any{"id": &s.ID, "name": &s.Name, "format": &s.Format, "action": &s.Action, "url": &s.URL,
			"enabled": &s.Enabled, "preset": &s.Preset, "target": &s.Target, "updateHours": &s.UpdateHours}) {
			return fail()
		}
	case "rules":
		if id != nil || rules == nil || sub != nil || len(rules) > 256 {
			return fail()
		}
		c.Rules = []dnsrules.Rule{}
		for _, b := range rules {
			var v dnsrules.Rule
			if !dnsFields(b, map[string]any{"name": &v.Name, "match": &v.Match, "action": &v.Action, "ipv4": &v.IPv4, "ipv6": &v.IPv6, "enabled": &v.Enabled, "remark": &v.Remark}) {
				return fail()
			}
			c.Rules = append(c.Rules, v)
		}
	default:
		return fail()
	}
	return c, true
}

type dnsField struct{ v any }

func (f dnsField) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return dnsrules.ErrRule
	}
	return json.Unmarshal(b, f.v)
}
func dnsFields(b []byte, fields map[string]any) bool {
	for k, v := range fields {
		fields[k] = &dnsField{v}
	}
	return decodeFields(json.NewDecoder(bytes.NewReader(b)), fields)
}
