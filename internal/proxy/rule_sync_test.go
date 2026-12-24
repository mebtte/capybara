package proxy

import (
	"errors"
	"slices"
	"testing"

	"capybara/internal/openwrt"
)

func TestSyncIdentityAndEdit(t *testing.T) {
	m := isolated(t)
	// 旧配置初次打开和再次读取返回同一个身份.
	c := Config{Secret: randomHex(32), Rules: Rules{Direct: []string{"a.example"}}}
	if err := m.commit(t.Context(), image{}, c, nil, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
	read := func() []SyncRule {
		rows, err := m.ReadRules()
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	initial := read()
	if !slices.Equal(initial, read()) {
		t.Fatal(initial)
	}
	note := "文档"
	submit(t, m, Command{Action: "rule", Revision: c.Rules.customRevision(), Original: &initial[0].RuleEntry, Mode: "proxy", Value: "b.example", Remark: &note})
	changed := read()
	if changed[0].ID != initial[0].ID || changed[0].Remark != note || changed[0].Mode != "proxy" {
		t.Fatal(changed)
	}
	if !errors.Is(m.ApplyRules(t.Context(), openwrt.Revision(initial), initial), ErrChanged) {
		t.Fatal("旧快照覆盖了本机变更")
	}
	submit(t, m, Command{Action: "subscription", Name: "test", URL: "https://example.org"})
	next := []SyncRule{{ID: "0123456789", RuleEntry: RuleEntry{Mode: "proxy", Value: "b.example", Remark: "更新"}}}
	if err := m.ApplyRules(t.Context(), openwrt.Revision(changed), next); err != nil || !slices.Equal(read(), next) || len(snapshotState(t, m).Subscriptions) != 1 {
		t.Fatal(err, read())
	}
	before := snapshotState(t, m)
	submit(t, m, Command{Action: "delete-rule", Revision: before.Rules.Revision, Original: &next[0].RuleEntry})
	submit(t, m, Command{Action: "rule", Revision: snapshotState(t, m).Rules.Revision, Mode: "direct", Value: "b.example"})
	if read()[0].ID == next[0].ID || read()[0].Remark != "" {
		t.Fatal(read())
	}
}

func TestSyncProcessLock(t *testing.T) {
	a, b := isolated(t), isolated(t)
	b.root = a.root
	release, err := a.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := b.ReadRules(); err != ErrBusy {
		t.Fatal(err)
	}
	if err := b.ApplyRules(t.Context(), openwrt.Revision([]SyncRule{}), []SyncRule{}); err != ErrBusy {
		t.Fatal(err)
	}
	if _, err := b.ReadOutlets(); err != ErrBusy {
		t.Fatal(err)
	}
	empty := SyncOutlets{[]SyncSubscription{}, []SyncGroup{}}
	if err := b.ApplyOutlets(t.Context(), openwrt.Revision(empty), empty); err != ErrBusy {
		t.Fatal(err)
	}
	if err := b.Recover(t.Context()); err != ErrBusy {
		t.Fatal(err)
	}
}
