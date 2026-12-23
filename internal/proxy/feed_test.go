package proxy

import (
	"errors"
	"strings"
	"testing"
)

func TestDNSFeedProtectsOutlets(t *testing.T) {
	m := isolated(t)
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	submit(t, m, Command{Action: "group", Name: "分组", Strategy: "fallback", Members: []Member{}})
	st := snapshotState(t, m)
	for _, q := range []Command{
		{Action: "delete", ID: st.Subscriptions[0].ID, Revision: st.Subscriptions[0].Revision},
		{Action: "delete", ID: st.Groups[0].ID, Revision: st.Groups[0].Revision},
	} {
		m.BindDNSRules(func(id string) (bool, error) { return false, errors.New("test") })
		if err := m.Execute(t.Context(), q, nil, nil); err == nil || !strings.Contains(err.Error(), "读取域名规则") {
			t.Fatal("配置读取失败时应保留出口", err)
		}
		m.BindDNSRules(func(id string) (bool, error) { return id == q.ID, nil })
		if err := m.Execute(t.Context(), q, nil, nil); err == nil || !strings.Contains(err.Error(), "域名规则订阅正在使用") {
			t.Fatal("在用的出口被删除", err)
		}
		m.BindDNSRules(func(id string) (bool, error) { return false, nil })
		submit(t, m, q)
	}
}
