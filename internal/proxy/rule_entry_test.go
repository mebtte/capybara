package proxy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestRuleEntryEdits(t *testing.T) {
	m := isolated(t)
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	initial := snapshotState(t, m)
	submit(t, m, Command{Action: "rules", Revision: initial.Rules.Revision,
		Direct: []string{"a.example", "b.example", "c.example"}, Proxy: []string{"2001:db8::1"}})
	before := snapshotState(t, m).Rules
	// 下载出口和单条规则各自核对. 相同列表快照中的两次独立编辑都能保存.
	submit(t, m, Command{Action: "rule-update-target", Revision: initial.Rules.UpdateRevision, Target: initial.Subscriptions[0].ID})
	edit := Command{Action: "rule", Revision: before.Revision, Original: &RuleEntry{Mode: "direct", Value: "b.example"}, Mode: "direct", Value: "192.0.2.4/24"}
	add := Command{Action: "rule", Revision: before.Revision, Mode: "proxy", Value: " D.EXAMPLE. "}
	submit(t, m, add)
	submit(t, m, edit)
	current := snapshotState(t, m).Rules
	if !slices.Equal(current.Direct, []string{"a.example", "192.0.2.0/24", "c.example"}) ||
		!slices.Equal(current.Proxy, []string{"2001:db8::1", "d.example"}) || current.UpdateTarget != initial.Subscriptions[0].ID {
		t.Fatal(current)
	}
	remove := Command{Action: "delete-rule", Revision: before.Revision, Original: edit.Original}
	// 旧条目已被替换, 即使对应位置仍存在也要拒绝; 并发添加相同地址同样触发重读.
	for _, stale := range []Command{edit, add, remove, {Action: "rule", Revision: before.Revision, Mode: "direct", Value: "d.example"}} {
		if !errors.Is(m.Check(stale), ErrChanged) || !errors.Is(m.Execute(t.Context(), stale, nil, nil), ErrChanged) {
			t.Fatalf("接受过期变更: %+v", stale)
		}
	}
	move := Command{Action: "rule", Revision: current.Revision, Original: &RuleEntry{Mode: "direct", Value: current.Direct[1]}, Mode: "proxy", Value: current.Direct[1]}
	submit(t, m, move)
	remove.Revision, remove.Original = current.Revision, move.Original
	if !errors.Is(m.Execute(t.Context(), remove, nil, nil), ErrChanged) {
		t.Fatal("原地址的分流方式已改变")
	}
	latest := snapshotState(t, m).Rules
	if !slices.Equal(latest.Direct, []string{"a.example", "c.example"}) ||
		!slices.Equal(latest.Proxy, []string{"2001:db8::1", "d.example", "192.0.2.0/24"}) {
		t.Fatal(latest)
	}
	remove.Revision, remove.Original = latest.Revision, &RuleEntry{Mode: "proxy", Value: latest.Proxy[2]}
	submit(t, m, remove)
	updated := snapshotState(t, m).Rules
	if !slices.Equal(updated.Proxy, current.Proxy) || updated.UpdateRevision != current.UpdateRevision ||
		!errors.Is(m.Execute(t.Context(), remove, nil, nil), ErrChanged) {
		t.Fatal(updated)
	}
}

func TestRuleEntryValidation(t *testing.T) {
	c := Config{Rules: Rules{Direct: []string{"a.example", "192.0.2.0/24"}, Proxy: []string{"2001:db8::1"}}}
	rev := c.Rules.customRevision()
	for _, q := range []Command{
		{Action: "rule", Mode: "direct", Value: "b.example"},
		{Action: "rule", Revision: "bad", Mode: "direct", Value: "b.example"},
		{Action: "rule", Revision: rev, Mode: "other", Value: "b.example"},
		{Action: "rule", Revision: rev, Mode: "proxy", Value: "A.EXAMPLE."},
		{Action: "rule", Revision: rev, Mode: "proxy", Value: "a.example.."},
		{Action: "rule", Revision: rev, Mode: "direct", Value: "192.0.2.255/24"},
		{Action: "rule", Revision: rev, Mode: "direct", Value: "2001:db8::1/128", Original: &RuleEntry{Mode: "direct", Value: "a.example"}},
		{Action: "rule", Revision: rev, Mode: "proxy", Value: "b.example\nc.example"},
		{Action: "rule", Revision: rev, Mode: "proxy", Value: "https://example.org"},
		{Action: "delete-rule", Revision: rev},
		{Action: "delete-rule", Revision: rev, Original: &RuleEntry{Mode: "other", Value: "a.example"}},
		{Action: "delete-rule", Revision: rev, Original: &RuleEntry{Mode: "direct", Value: "A.EXAMPLE"}},
	} {
		if err := c.edit(q); err == nil || errors.Is(err, ErrChanged) || c.Rules.customRevision() != rev {
			t.Fatal(q, err)
		}
	}
	for i := 3; i < maxCustomRules; i++ {
		c.Rules.Direct = append(c.Rules.Direct, fmt.Sprintf("r%d.example", i))
	}
	q := Command{Action: "rule", Revision: c.Rules.customRevision(), Mode: "proxy", Value: "b.example"}
	if c.edit(q) == nil {
		t.Fatal("规则超限")
	}
	q.Original = &RuleEntry{Mode: "direct", Value: "a.example"}
	if err := c.edit(q); err != nil || !slices.Equal(c.Rules.Proxy, []string{"2001:db8::1", "b.example"}) {
		t.Fatal(err, c.Rules.Proxy)
	}
}

func TestRuleEntryRollback(t *testing.T) {
	m, _ := interruptedEdit(t)
	remark := "办公网络"
	q := Command{Action: "rule", Revision: Rules{}.customRevision(), Mode: "direct", Value: "a.example", Remark: &remark}
	m.apply = func(_ context.Context, c Config, _ bool) error {
		if len(c.Rules.Direct) > 0 {
			return errStartup
		}
		return nil
	}
	if err := m.Execute(t.Context(), q, nil, nil); !errors.Is(err, errStartup) || m.Pending() {
		t.Fatal(err)
	}
	if state := snapshotState(t, m); state.Rules.Revision != q.Revision || len(state.Rules.Remarks) != 0 || len(state.Groups) != 0 {
		t.Fatal(state)
	}
	m.apply = func(context.Context, Config, bool) error { return nil }
	submit(t, m, q)
}
