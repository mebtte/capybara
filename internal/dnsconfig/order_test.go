package dnsconfig

import (
	"context"
	"errors"
	"slices"
	"testing"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

func TestAdditionalPresetsKeepLocalPriority(t *testing.T) {
	m, _ := fixture(t)
	initial := state(t, m)
	p := dnsrules.Presets()
	if len(initial.Subscriptions) != len(p) || len(p) < 7 {
		t.Fatal(initial.Subscriptions)
	}
	// 模拟已经排过序的旧版四项预置. 新来源首次出现时保持关闭.
	previous := []dnsrules.Subscription{p[2], p[1], p[3], p[0]}
	previous[0].Enabled, previous[0].UpdateHours = true, 12
	c := config{Rules: []dnsrules.Rule{}, Subscriptions: previous, Caches: map[string]Cache{}}
	if err := m.save(configFile, c); err != nil {
		t.Fatal(err)
	}
	s := state(t, m)
	extra := []string{"adblock-dns-lite", "oisd-small", "hagezi-pro"}
	if len(s.Subscriptions) < len(previous)+len(extra) {
		t.Fatal(s.Subscriptions)
	}
	for i, original := range previous {
		if s.Subscriptions[i].Subscription != original {
			t.Fatal(s.Subscriptions[i])
		}
	}
	for i, id := range extra {
		f := s.Subscriptions[len(previous)+i]
		if f.ID != id || !f.Preset || f.Enabled || f.Pending || f.Action != "block" || f.Format != "adguard" || f.UpdateHours != 24 {
			t.Fatal(f)
		}
	}
	if err := m.Reorder(t.Context(), orderRevision(previous), true, []string{p[0].ID, p[1].ID, p[2].ID, p[3].ID}); !errors.Is(err, ErrChanged) {
		t.Fatal("旧版排序请求应重新核对新增的预置订阅", err)
	}
}

func TestSubscriptionOrderMigration(t *testing.T) {
	m, _ := fixture(t)
	ctx := t.Context()
	first := state(t, m)
	// 旧版配置先写预置, 后写自定义. 新增的预置项追加到本机已有顺序之后.
	p := dnsrules.Presets()
	p[1].Target, p[1].UpdateHours, p[1].Enabled = "s0000000000000001", 12, true
	user := dnsrules.Subscription{ID: openwrt.Revision("feed"), Name: "user", URL: "https://example.org/hosts", Format: "hosts", Action: "block"}
	c := config{Rules: []dnsrules.Rule{}, Subscriptions: []dnsrules.Subscription{p[1], p[0], user}, Caches: map[string]Cache{}}
	if err := m.save(configFile, c); err != nil {
		t.Fatal(err)
	}
	next := state(t, m)
	if len(next.Subscriptions) != len(first.Subscriptions)+1 || next.Subscriptions[0].Subscription != user ||
		next.Subscriptions[1].Subscription != p[1] || next.Subscriptions[2].Subscription != p[0] || next.Subscriptions[3].Subscription != p[2] {
		t.Fatal(next.Subscriptions)
	}
	// WebDAV 修改自定义订阅时保留本机预置顺序和出口.
	user.Name = "renamed"
	if err := m.SyncSubscriptions(ctx, openwrt.Revision([]dnsrules.Subscription{next.Subscriptions[0].Subscription}), []dnsrules.Subscription{user}); err != nil {
		t.Fatal(err)
	}
	s := state(t, m)
	if !slices.Equal(s.Subscriptions[1:], next.Subscriptions[1:]) || s.Subscriptions[0].Subscription != user {
		t.Fatal(s.Subscriptions)
	}
}

func TestReorderSubscriptions(t *testing.T) {
	m, router := fixture(t)
	ctx := t.Context()
	presets := dnsrules.Presets()
	custom := dnsrules.Subscription{Name: "block", URL: "https://example.org/block", Enabled: true, Action: "block", Format: "auto"}
	add := func(row dnsrules.Subscription) {
		t.Helper()
		row.Enabled = true
		if err := m.Edit(ctx, state(t, m).SubscriptionsRevision, row, false); err != nil {
			t.Fatal(err)
		}
	}
	add(presets[0])
	add(presets[1])
	add(custom)
	custom.Name, custom.Action, custom.URL = "allow", "allow", "https://example.org/allow"
	add(custom)
	calls := 0
	m.fetch = func(_ context.Context, _ dnsrules.FeedProxy, s dnsrules.Subscription) ([]dnsrules.Rule, int, error) {
		calls++
		name, mode := "example.org", "suffix"
		if s.Preset {
			name, mode = "ads.example.org", "exact"
		}
		return []dnsrules.Rule{{Name: name, Match: mode, Action: s.Action, Enabled: true}}, 0, nil
	}
	if err := m.Auto(ctx, true); err != nil {
		t.Fatal(err)
	}
	check := func(source string) {
		t.Helper()
		x, err := dnsrules.Load(m.path("rules"))
		if err != nil {
			t.Fatal(err)
		}
		if _, got := x.Explain("ads.example.org"); got != source {
			t.Fatalf("published source %q, want %q", got, source)
		}
	}
	check("block")
	s := state(t, m)
	a, b := s.Subscriptions[0], s.Subscriptions[1]
	order := []string{b.ID, a.ID}
	for _, invalid := range [][]string{nil, {a.ID}, {b.ID, b.ID}, {a.ID, presets[0].ID}, {a.ID, "unknown"}} {
		if err := m.Reorder(ctx, s.CustomRevision, false, invalid); !errors.Is(err, ErrOrder) {
			t.Fatal(invalid, err)
		}
	}
	// 同组内容更新与另一组排序都能保留. 读取时版本按 ID 序列区分.
	b.UpdateHours = 12
	add(b.Subscription)
	var ids []string
	for _, p := range presets {
		ids = append(ids, p.ID)
	}
	ids[0], ids[1] = ids[1], ids[0]
	if err := m.Reorder(ctx, s.PresetRevision, true, ids); err != nil {
		t.Fatal(err)
	}
	if err := m.Reorder(ctx, s.CustomRevision, false, order); err != nil {
		t.Fatal(err)
	}
	check("allow")
	changed := state(t, m)
	if changed.Subscriptions[0] != b || changed.Subscriptions[1] != a || changed.Subscriptions[2].ID != ids[0] {
		t.Fatal(changed.Subscriptions)
	}
	if err := m.Reorder(ctx, s.CustomRevision, false, order); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	// 重载中断后回滚, 恢复后用最新顺序重新提交, 沿用原有缓存.
	slices.Reverse(order)
	router.fail = true
	if err := m.Reorder(ctx, changed.CustomRevision, false, order); !errors.Is(err, ErrApply) || !m.Pending() {
		t.Fatal(err)
	}
	router.fail = false
	if err := m.Recover(ctx); err != nil || m.Pending() {
		t.Fatal(err)
	}
	check("allow")
	if err := m.Reorder(ctx, changed.CustomRevision, false, order); err != nil {
		t.Fatal(err)
	}
	check("block")
	if err := m.SyncSubscriptions(ctx, openwrt.Revision([]dnsrules.Subscription{a.Subscription, b.Subscription}), []dnsrules.Subscription{}); err != nil {
		t.Fatal(err)
	}
	check(presets[1].Name)
	if err := m.Auto(ctx, true); err != nil || calls != 4 {
		t.Fatal(err, calls)
	}
}
