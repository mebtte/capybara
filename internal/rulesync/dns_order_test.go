package rulesync

import (
	"errors"
	"slices"
	"testing"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

func feedIDs(s dnsconfig.State, preset bool) []string {
	var ids []string
	for _, f := range s.Subscriptions {
		if f.Preset == preset {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

func addFeeds(t *testing.T, m *Manager) []string {
	t.Helper()
	for _, name := range []string{"one", "two", "three"} {
		f := dnsrules.Subscription{Name: name, URL: "https://example.org/" + name, Format: "auto", Action: "block"}
		if err := m.dns.Edit(t.Context(), dnsState(t, m).SubscriptionsRevision, f, false); err != nil {
			t.Fatal(err)
		}
	}
	return feedIDs(dnsState(t, m), false)
}

func reorder(t *testing.T, m *Manager, ids ...string) {
	t.Helper()
	if err := m.dns.Reorder(t.Context(), dnsState(t, m).CustomRevision, false, ids); err != nil {
		t.Fatal(err)
	}
}

func TestSyncFeedOrder(t *testing.T) {
	for _, method := range []webdav.LockMethod{"", webdav.LockMove, webdav.LockCopy} {
		ctx := t.Context()
		dir := newDirectory(t)
		dir.lockMethod = method
		a, b := dir.dnsRouter(t), dir.dnsRouter(t)
		ids := addFeeds(t, a)
		ja, jb := a.Job(webdav.Subscriptions), b.Job(webdav.Subscriptions)
		run(t, ja, "enable")
		run(t, jb, "enable")
		initial := dnsState(t, b)
		presets := feedIDs(initial, true)
		slices.Reverse(presets)
		if err := b.dns.Reorder(ctx, initial.PresetRevision, true, presets); err != nil {
			t.Fatal(err)
		}
		// 纯顺序变动传播到另一端, 与本地预置订阅顺序和名称编辑独立合并.
		reorder(t, a, ids[1], ids[2], ids[0])
		run(t, ja, "sync")
		sb := dnsState(t, b)
		f := dnsFeed(t, sb, ids[0]).Subscription
		f.Name = "renamed"
		if err := b.dns.Edit(ctx, sb.SubscriptionsRevision, f, false); err != nil {
			t.Fatal(err)
		}
		if s := run(t, jb, "sync"); len(s.Conflicts) > 0 {
			t.Fatal(s)
		}
		run(t, ja, "sync")
		sa, sb := dnsState(t, a), dnsState(t, b)
		for _, state := range []dnsconfig.State{sa, sb} {
			if !slices.Equal(feedIDs(state, false), []string{ids[1], ids[2], ids[0]}) || dnsFeed(t, state, ids[0]).Name != f.Name {
				t.Fatal(state)
			}
		}
		if !slices.Equal(feedIDs(sb, true), presets) || !slices.Equal(feedIDs(sa, true), feedIDs(initial, true)) {
			t.Fatal("preset order changed")
		}
	}
}

func TestSyncFeedOrderConflict(t *testing.T) {
	dir := newDirectory(t)
	a, b := dir.dnsRouter(t), dir.dnsRouter(t)
	ids := addFeeds(t, a)
	ja, jb := a.Job(webdav.Subscriptions), b.Job(webdav.Subscriptions)
	run(t, ja, "enable")
	run(t, jb, "enable")
	reorder(t, a, ids[1], ids[0], ids[2])
	reorder(t, b, ids[2], ids[0], ids[1])
	run(t, ja, "sync")
	s := run(t, jb, "sync")
	if len(s.Conflicts) != 1 {
		t.Fatal(s)
	}
	c := s.Conflicts[0]
	if c.Base.Order[0].ID != ids[0] || c.Local.Order[0].ID != ids[2] || c.Remote.Order[0].ID != ids[1] {
		t.Fatal(c)
	}
	resolve := func(s Status) error {
		work, err := jb.Start(t.Context(), Command{Action: "resolve", Revision: s.Revision, Choices: map[string]string{s.Conflicts[0].ID: "remote"}})
		if err != nil {
			return err
		}
		return work(t.Context())
	}
	reorder(t, a, ids[1], ids[2], ids[0])
	run(t, ja, "sync")
	if err := resolve(s); !errors.Is(err, ErrChanged) || feedIDs(dnsState(t, b), false)[0] != ids[2] {
		t.Fatal("stale confirmation", err)
	}
	if err := resolve(status(t, jb)); err != nil || !slices.Equal(feedIDs(dnsState(t, b), false), feedIDs(dnsState(t, a), false)) {
		t.Fatal("reconfirmation", err)
	}
}

func TestMergeFeedOrder(t *testing.T) {
	j := newDirectory(t).dnsRouter(t).Job(webdav.Subscriptions)
	feeds := func(names string) []item {
		var list []dnsrules.Subscription
		for _, ch := range names {
			name := string(ch)
			list = append(list, dnsrules.Subscription{ID: openwrt.Revision(name), Name: name, URL: "https://example.org/" + name, Format: "auto", Action: "block"})
		}
		return feedRows(list)
	}
	for _, tc := range []struct{ base, local, remote, want string }{
		{"abc", "cba", "abxc", "xcba"},
		{"abc", "abcx", "cba", "cbax"},
		{"abc", "cb", "abc", "cb"},
		{"abc", "ac", "cba", "ca"},
		{"abc", "axbc", "aybc", "ayxbc"},
		{"abc", "cba", "cba", "cba"},
	} {
		got, conflicts, err := j.merge(feeds(tc.base), feeds(tc.local), feeds(tc.remote), nil, false)
		if err != nil || len(conflicts) > 0 || !slices.Equal(got, feeds(tc.want)) {
			t.Fatal(tc, got, conflicts, err)
		}
	}
	// 断电后无法确认上次上传结果, 若差异仅为顺序, 仍需核对.
	s := saved{Base: feeds("abc"), Upload: feeds("cab")}
	got, err := j.compare(&s, Command{}, feeds("abc"), "rev", feeds("bac"), "tag")
	if err != nil || got != nil || s.Conflict == nil || len(s.Conflict.Conflicts) != 1 {
		t.Fatal(s, err)
	}
}

func TestFeedOrderRecoveryPreservesNewEdits(t *testing.T) {
	dir := newDirectory(t)
	m := dir.dnsRouter(t)
	j := m.Job(webdav.Subscriptions)
	ids := addFeeds(t, m)
	run(t, j, "enable")
	c, err := m.load()
	if err != nil {
		t.Fatal(err)
	}
	s, err := j.state(c)
	if err != nil {
		t.Fatal(err)
	}
	// 本机写入待确认时中断. 用户又调整了顺序, 其余字段与上次目标完全相同.
	target := []item{s.Base[1], s.Base[0], s.Base[2]}
	s.Pending = &pending{openwrt.Revision(feedValues(s.Base)), target, target}
	if err := j.save(s); err != nil {
		t.Fatal(err)
	}
	reorder(t, m, ids[2], ids[0], ids[1])
	for range 2 {
		if err := m.Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	after, err := j.state(c)
	if err != nil || after.Pending != nil || !after.Review || !slices.Equal(after.Base, s.Base) {
		t.Fatal(after, err)
	}
	if st := run(t, j, "sync"); len(st.Conflicts) != 1 || st.Conflicts[0].Local.Order[0].ID != ids[2] {
		t.Fatal(st)
	}
}
