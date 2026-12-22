package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func isolated(t *testing.T) *Manager {
	t.Helper()
	m := New()
	m.deps = func(context.Context) error { return nil }
	m.inspect = func(context.Context, string, string) error { return nil }
	m.preflight = func(context.Context, Config) error { return nil }
	m.root = filepath.Join(t.TempDir(), "proxy")
	m.apply = func(context.Context, Config, bool) error { return nil }
	m.check = func(Config, bool) error { return nil }
	m.ready = func(context.Context, Config) bool { return true }
	return m
}
func snapshotState(t *testing.T, m *Manager) State {
	t.Helper()
	state, err := m.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return state
}
func submit(t *testing.T, m *Manager, q Command) {
	t.Helper()
	if err := m.Execute(t.Context(), q, nil, nil); err != nil {
		t.Fatalf("%s: %v", q.Action, err)
	}
	if m.Pending() {
		t.Fatal("操作成功后仍有恢复任务")
	}
}
func TestProxyEditAndRedaction(t *testing.T) {
	m := isolated(t)
	original := snapshotState(t, m)
	if original.Service.Installed || original.Service.Enabled || original.Service.DownloadURL != kernelURL(recommended) {
		t.Fatal(original)
	}
	if _, err := os.Stat(m.root); !os.IsNotExist(err) {
		t.Fatal("读取创建了安装目录")
	}
	for _, name := range []string{"第一", "第二"} {
		submit(t, m, Command{Action: "subscription", Name: name, URL: "https://example.com/test?password=private"})
	}
	s := snapshotState(t, m)
	a, b := s.Subscriptions[0], s.Subscriptions[1]
	if !a.AutoUpdate || a.URL != "" || b.ID == a.ID {
		t.Fatal(a, b)
	}
	disabled := false
	update := Command{Action: "subscription", ID: a.ID, Revision: a.Revision, Name: "首选", AutoUpdate: &disabled}
	submit(t, m, update)
	if !errors.Is(m.Check(update), ErrChanged) {
		t.Fatal("接受过期订阅编辑")
	}
	submit(t, m, Command{Action: "subscription", ID: b.ID, Revision: b.Revision, Name: "备用"})
	config, _, err := m.load()
	if err != nil || !strings.Contains(config.Subscriptions[0].URL, "private") || config.Subscriptions[0].AutoUpdate {
		t.Fatal(err)
	}
	data, _ := json.Marshal(snapshotState(t, m))
	if bytes.Contains(data, []byte("private")) || bytes.Contains(data, []byte(config.Secret)) {
		t.Fatal("泄漏凭证")
	}
	members := []Member{{Subscription: b.ID, Node: "香港 01"}, {Subscription: a.ID, Node: "香港 01"}}
	submit(t, m, Command{Action: "group", Name: "香港", Strategy: "fallback", Members: members})
	s = snapshotState(t, m)
	group := s.Groups[0]
	if !slices.Equal(group.Members, members) {
		t.Fatal(group)
	}
	if err := m.Execute(t.Context(), Command{Action: "delete", ID: b.ID, Revision: s.Subscriptions[1].Revision}, nil, nil); !errors.Is(err, ErrReferenced) {
		t.Fatal(err)
	}
	q := Command{Action: "device", MAC: "02:11:22:33:44:55", Mode: "global", Target: group.ID}
	submit(t, m, q)
	if err := m.Check(q); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if err := m.Execute(t.Context(), Command{Action: "delete", ID: group.ID, Revision: group.Revision}, nil, nil); !errors.Is(err, ErrReferenced) {
		t.Fatal(err)
	}
	d := snapshotState(t, m).Devices[0]
	submit(t, m, Command{Action: "device", MAC: "02:11:22:33:44:56", Mode: "smart", Target: b.ID})
	submit(t, m, Command{Action: "device", MAC: d.MAC, Revision: d.Revision, Mode: "direct"})
	submit(t, m, Command{Action: "group", ID: group.ID, Revision: group.Revision, Name: group.Name, Strategy: group.Strategy, Members: []Member{}})
	group = snapshotState(t, m).Groups[0]
	submit(t, m, Command{Action: "delete", ID: group.ID, Revision: group.Revision})
	if state := snapshotState(t, m); len(state.Groups) != 0 || len(state.Devices) != 1 || state.Devices[0].Target != b.ID {
		t.Fatal(state)
	}
}
func TestProxyEditValidation(t *testing.T) {
	m := isolated(t)
	for _, bad := range []Command{
		{Action: "subscription", Name: "bad", URL: "file:///etc/passwd"},
		{Action: "subscription", Name: "bad", URL: "https://u@example.com/data"},
		{Action: "subscription", Name: "\u0001", URL: "https://example.com"},
		{Action: "group", Name: "g", Strategy: "select", Members: []Member{}},
		{Action: "group", Name: "g", Strategy: "fallback", Members: []Member{{Subscription: "s111", Node: "node"}}},
		{Action: "device", MAC: "00:00:00:00:00:00", Mode: "direct"},
		{Action: "device", MAC: "02:11:22:33:44:55", Mode: "smart", Target: "节点名"},
		{Action: "device", MAC: "02:11:22:33:44:55", Mode: "direct", Target: "s111"},
		{Action: "start", Revision: "bad"},
	} {
		if err := m.Execute(t.Context(), bad, nil, nil); err == nil {
			t.Fatal(bad.Action)
		}
	}
	r := snapshotState(t, m).Rules
	rules := Command{Action: "rules", Revision: r.Revision, Direct: []string{"Example.org.", "192.0.2.4/24"}, Proxy: []string{"2001:db8::3"}}
	submit(t, m, rules)
	state := snapshotState(t, m)
	if !slices.Equal(state.Rules.Direct, []string{"example.org", "192.0.2.0/24"}) || !errors.Is(m.Check(rules), ErrChanged) {
		t.Fatal(state)
	}
	for _, bad := range []string{"EXAMPLE.ORG.", "192.0.2.0/24", "a,b", "example.org\nRULE,foo", "::ffff:192.0.2.1", "example.org/path", "192.0.2.444"} {
		q := Command{Action: "rules", Revision: state.Rules.Revision, Direct: state.Rules.Direct, Proxy: []string{bad}}
		if err := m.Execute(t.Context(), q, nil, nil); err == nil {
			t.Fatal(bad)
		}
	}
}
