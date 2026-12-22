package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestRuleUpdateTargetEdits(t *testing.T) {
	m := isolated(t)
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	submit(t, m, Command{Action: "group", Name: "分组", Strategy: "fallback", Members: []Member{}})
	before := snapshotState(t, m)
	sub, group := before.Subscriptions[0], before.Groups[0]
	if before.Rules.UpdateTarget != "" || before.Rules.UpdateRevision == "" {
		t.Fatal(before.Rules)
	}
	edit := Command{Action: "rule-update-target", Revision: before.Rules.UpdateRevision, Target: sub.ID}
	submit(t, m, edit)
	// 另一端仍能用原版本保存自定义列表, 切换出口或立即更新则要重新核对.
	submit(t, m, Command{Action: "rules", Revision: before.Rules.Revision, Direct: []string{"a.example"}, Proxy: []string{}})
	edit.Target = group.ID
	for _, cmd := range []Command{edit, {Action: "refresh-rules", Revision: before.Rules.UpdateRevision}} {
		if !errors.Is(m.Check(cmd), ErrChanged) || !errors.Is(m.Execute(t.Context(), cmd, nil, nil), ErrChanged) {
			t.Fatal("接受过期的更新出口", cmd)
		}
	}
	state := snapshotState(t, m)
	if state.Rules.UpdateTarget != sub.ID || !slices.Equal(state.Rules.Direct, []string{"a.example"}) {
		t.Fatal(state.Rules)
	}
	checkDelete := func(id, revision string) {
		t.Helper()
		cmd := Command{Action: "delete", ID: id, Revision: revision}
		if err := m.Execute(t.Context(), cmd, nil, nil); !errors.Is(err, ErrReferenced) {
			t.Fatal("应保护规则库使用的出口", err)
		}
	}
	checkDelete(sub.ID, sub.Revision)
	edit.Revision = state.Rules.UpdateRevision
	submit(t, m, Command{Action: "rules", Revision: state.Rules.Revision, Direct: []string{}, Proxy: []string{"b.example"}})
	submit(t, m, edit)
	checkDelete(group.ID, group.Revision)
	state = snapshotState(t, m)
	if state.Rules.UpdateTarget != group.ID || !slices.Equal(state.Rules.Proxy, []string{"b.example"}) {
		t.Fatal(state.Rules)
	}
	if err := m.Check(Command{Action: "refresh-rules", Revision: state.Rules.UpdateRevision}); err != nil {
		t.Fatal(err)
	}
	submit(t, m, Command{Action: "rule-update-target", Revision: state.Rules.UpdateRevision})
	submit(t, m, Command{Action: "delete", ID: group.ID, Revision: group.Revision})
	for _, id := range []string{group.ID, "DIRECT", "http://example.org", "src-" + sub.ID} {
		cmd := Command{Action: "rule-update-target", Revision: snapshotState(t, m).Rules.UpdateRevision, Target: id}
		if err := m.Execute(t.Context(), cmd, nil, nil); !errors.Is(err, ErrChanged) {
			t.Fatal(id, err)
		}
	}
}

func TestRuleUpdateRollback(t *testing.T) {
	m, _ := interruptedEdit(t)
	// 保存前先恢复上次中断的事务, 再核对本次操作的出口版本.
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	before := snapshotState(t, m)
	cmd := Command{Action: "rule-update-target", Target: before.Subscriptions[0].ID, Revision: before.Rules.UpdateRevision}
	m.apply = func(_ context.Context, c Config, _ bool) error {
		if c.Rules.UpdateTarget != "" {
			return errStartup
		}
		return nil
	}
	if err := m.Execute(t.Context(), cmd, nil, nil); !errors.Is(err, errStartup) || m.Pending() {
		t.Fatal(err)
	}
	if state := snapshotState(t, m); state.Rules.UpdateTarget != "" || state.Service.Reason != "" {
		t.Fatal(state)
	}
	m.apply = func(context.Context, Config, bool) error { return nil }
	submit(t, m, cmd)
	c, _, err := m.load()
	if err != nil || c.Rules.UpdateTarget != cmd.Target {
		t.Fatal(err, c.Rules)
	}
	c.Subscriptions = nil
	data, _ := json.Marshal(c)
	if _, err := loadConfig(data); !errors.Is(err, ErrConflict) {
		t.Fatal("应识别更新出口引用丢失", err)
	}
}

func TestRuleUpdateTemplate(t *testing.T) {
	c := coreExample()
	base := runtimeTemplate(t, c)
	for _, tc := range []struct{ id, want string }{{"", "DIRECT"}, {"s2", "s2"}, {"g1", "rule-update"}, {"g3", "rule-update"}} {
		c.Rules.UpdateTarget = tc.id
		cfg := runtimeTemplate(t, c)
		for _, key := range []string{"proxy-providers", "sub-rules", "rules"} {
			if !reflect.DeepEqual(cfg[key], base[key]) {
				t.Fatal("更新出口影响其他配置", tc, key)
			}
		}
		for _, name := range []string{"domain-cn", "ip-cn"} {
			provider := cfg["rule-providers"].(map[string]any)[name].(map[string]any)
			if provider["proxy"] != tc.want || provider["interval"] != float64(dailyInterval) {
				t.Fatal(tc, provider)
			}
		}
		if tc.id == "g3" {
			groups := cfg["proxy-groups"].([]any)
			last := groups[len(groups)-1].(map[string]any)
			if last["name"] != tc.want || !reflect.DeepEqual(last["proxies"], []any{"REJECT"}) {
				t.Fatal(last)
			}
		}
	}
}

func TestRuleUpdateFailure(t *testing.T) {
	c := coreExample()
	api := fakeController(t, func(key string) (int, string) {
		switch key {
		case "GET /version":
			return http.StatusOK, testVersion
		case "PUT /providers/rules/domain-cn":
			return http.StatusNoContent, ""
		}
		return http.StatusServiceUnavailable, "secret"
	})
	for target, want := range map[string]string{"": "直连", "s1": "代理"} {
		c.Rules.UpdateTarget = target
		err := api.act(t.Context(), c, "refresh-rules", "")
		if err == nil || !strings.Contains(err.Error(), "IP") || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Fatal(target, err)
		}
	}
}
