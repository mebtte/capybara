package proxy

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestGroupSubscriptionEdit(t *testing.T) {
	m := isolated(t)
	for _, name := range []string{"A", "B"} {
		submit(t, m, Command{Action: "subscription", Name: name, URL: "https://example.com/" + name})
	}
	subs := snapshotState(t, m).Subscriptions
	a, b := subs[0], subs[1]
	all := Member{Subscription: a.ID, All: true}
	single := Member{Subscription: b.ID, Node: "香港"}
	edit := Command{Action: "group", Name: "常用", Strategy: "fallback", Members: []Member{all, single}}
	submit(t, m, edit)
	g := snapshotState(t, m).Groups[0]
	if !slices.Equal(g.Members, edit.Members) {
		t.Fatal(g)
	}
	remove := Command{Action: "delete", ID: a.ID, Revision: a.Revision}
	if err := m.Execute(t.Context(), remove, nil, nil); !errors.Is(err, ErrReferenced) {
		t.Fatal(err)
	}
	// 另一端修改订阅名称时仍按 ID 选取. 同一分组同时编辑时按成员的选择范围核对.
	edit.ID, edit.Revision = g.ID, g.Revision
	submit(t, m, Command{Action: "subscription", ID: b.ID, Revision: b.Revision, Name: "备用"})
	edit.Members = []Member{all, {Subscription: b.ID, All: true}}
	submit(t, m, edit)
	edit.Members = []Member{single}
	if err := m.Execute(t.Context(), edit, nil, nil); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	edit.Revision = snapshotState(t, m).Groups[0].Revision
	submit(t, m, edit)
	submit(t, m, remove)
	edit.Revision = snapshotState(t, m).Groups[0].Revision
	edit.Members = []Member{all}
	if err := m.Execute(t.Context(), edit, nil, nil); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
}

func TestGroupSubscriptionValidation(t *testing.T) {
	s := Subscription{ID: "s0123456789abcdef", URL: "https://example.com/nodes"}
	c := Config{Secret: randomHex(32), Subscriptions: []Subscription{s}}
	all := Member{Subscription: s.ID, All: true}
	node := Member{Subscription: s.ID, Node: "A"}
	for _, members := range [][]Member{
		{{Subscription: s.ID}}, {{Subscription: s.ID, Node: "A", All: true}},
		{all, all}, {node, node}, {all, node}, {node, all},
	} {
		if err := c.edit(Command{Action: "group", Name: "组", Strategy: "url-test", Members: members}); !errors.Is(err, ErrInvalid) {
			t.Fatal(members, err)
		}
		c.Groups = []Group{{ID: "g0123456789abcdef", Members: members}}
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(data); !errors.Is(err, ErrConflict) {
			t.Fatal(members, err)
		}
	}
}

func TestCoreGroupSubscription(t *testing.T) {
	c := coreExample()
	c.Groups[0].Members = []Member{{Subscription: "s2", All: true}, {Subscription: "s1", Node: "HK"}}
	c.Devices = []Device{{Mode: "smart", Target: "g1"}}
	c.Rules.UpdateTarget = "g1"
	// 三种出口共享来源和过滤顺序, 规则更新和 DNS 隧道各自保留空分组的回退方式.
	want := map[string]string{"g1": "DIRECT", "rule-update": "REJECT", "dns-g1": "REJECT"}
	for _, item := range runtimeTemplate(t, c)["proxy-groups"].([]any) {
		group := item.(map[string]any)
		id := group["name"].(string)
		if fallback, ok := want[id]; ok {
			if group["filter"] != "^s2:`^s1:HK\\z" || group["empty-fallback"] != fallback ||
				!slices.Equal(group["use"].([]any), []any{"src-s2", "src-s1"}) {
				t.Fatal(group)
			}
			delete(want, id)
		}
	}
	if len(want) > 0 {
		t.Fatal(want)
	}
}
