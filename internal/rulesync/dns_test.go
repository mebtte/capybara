package rulesync

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

type dnsDevice struct {
	root string
	*device
	enabled bool
}

func (d *dnsDevice) SetDNSUpdates(context.Context, bool) error { return nil }
func (d *dnsDevice) SubscriptionSyncEnabled() (bool, error)    { return d.enabled, nil }
func (d *dnsDevice) SubscriptionSyncSchedule(context.Context) (openwrt.RuleSyncSchedule, error) {
	return openwrt.RuleSyncSchedule{Enabled: d.enabled, Revision: openwrt.Revision(d.enabled)}, nil
}
func (d *dnsDevice) SetSubscriptionSyncSchedule(_ context.Context, on bool, rev string) error {
	if rev != openwrt.Revision(d.enabled) {
		return ErrChanged
	}
	d.enabled = on
	return nil
}
func (d *dnsDevice) LockDoHOutlets(_ context.Context, ids []string, _ bool) (map[string]*url.URL, func(), error) {
	return map[string]*url.URL{ids[0]: {}}, func() {}, nil
}
func (dir *directory) dnsRouter(t *testing.T) *Manager {
	m, base := dir.connect(t)
	d := &dnsDevice{device: base, root: filepath.Join(t.TempDir(), "dns")}
	m.device = d
	m.BindDNS(dnsconfig.New(d.root, d, d, func(context.Context, bool) error { return nil }))
	return m
}
func dnsState(t *testing.T, m *Manager) dnsconfig.State {
	s, err := m.dns.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func dnsFeed(t *testing.T, s dnsconfig.State, id string) dnsconfig.FeedStatus {
	t.Helper()
	for _, f := range s.Subscriptions {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("missing subscription %q", id)
	return dnsconfig.FeedStatus{}
}

func TestSyncOnlyCustomSubscriptions(t *testing.T) {
	for _, method := range []webdav.LockMethod{"", webdav.LockMove, webdav.LockCopy} {
		dir := newDirectory(t)
		dir.lockMethod = method
		a, b := dir.dnsRouter(t), dir.dnsRouter(t)
		ctx := t.Context()
		sa := dnsState(t, a)
		p := sa.Subscriptions[0].Subscription
		p.Enabled = true
		p.UpdateHours = 1
		if err := a.dns.Edit(ctx, sa.SubscriptionsRevision, p, false); err != nil {
			t.Fatal(err)
		}
		f := dnsrules.Subscription{Name: "custom", Format: "auto", Action: "block", URL: "https://example.org/list.txt", Target: "s0000000000000001", UpdateHours: 12, Enabled: true}
		if err := a.dns.Edit(ctx, dnsState(t, a).SubscriptionsRevision, f, false); err != nil {
			t.Fatal(err)
		}
		id := feedIDs(dnsState(t, a), false)[0]
		ja, jb := a.Job(webdav.Subscriptions), b.Job(webdav.Subscriptions)
		run(t, ja, "enable")
		data := dir.files["dns-subscriptions.json"]
		for _, s := range []string{"target", "preset", p.ID, p.Name, f.Target, "caches", "digest"} {
			if strings.Contains(data, s) {
				t.Fatalf("leaked %s: %s", s, data)
			}
		}
		run(t, jb, "enable")
		sb := dnsState(t, b)
		other := dnsFeed(t, sb, id)
		if dnsFeed(t, sb, p.ID).Enabled || other.URL != f.URL || other.Target != "" || !other.Pending {
			t.Fatal(sb)
		}
		other.UpdateHours = 24
		if err := b.dns.Edit(ctx, sb.SubscriptionsRevision, other.Subscription, false); err != nil {
			t.Fatal(err)
		}
		run(t, jb, "sync")
		run(t, ja, "sync")
		updated := dnsState(t, a)
		last := dnsFeed(t, updated, id)
		if last.UpdateHours != 24 || last.Target != f.Target || !dnsFeed(t, updated, p.ID).Enabled {
			t.Fatal(updated)
		}
	}
}

func TestSyncLegacyAndRuleConflict(t *testing.T) {
	dir := newDirectory(t)
	dir.files["hosts.json"] = `{"version":1,"hosts":[{"name":"nas.home","ip":"192.168.1.4"},{"name":"nas.home","ip":"fd00::1"}]}`
	a, b := dir.dnsRouter(t), dir.dnsRouter(t)
	ja, jb := a.For(true), b.For(true)
	run(t, ja, "enable")
	run(t, jb, "enable")
	for i, m := range []*Manager{a, b} {
		state := dnsState(t, m)
		if len(state.Rules) != 1 || state.Rules[0].IPv6 != "fd00::1" {
			t.Fatal(state)
		}
		state.Rules[0].Remark = []string{"a", "b"}[i]
		if err := m.dns.SetRules(t.Context(), state.Revision, state.Rules); err != nil {
			t.Fatal(err)
		}
	}
	run(t, ja, "sync")
	s := run(t, jb, "sync")
	if len(s.Conflicts) != 1 || s.Conflicts[0].Remote.DNSRule.Remark != "a" {
		t.Fatal(s)
	}
	work, err := jb.Start(t.Context(), Command{Action: "resolve", Revision: s.Revision, Choices: map[string]string{s.Conflicts[0].ID: "remote"}})
	if err != nil || work == nil {
		t.Fatal(err)
	}
	if err := work(t.Context()); err != nil {
		t.Fatal(err)
	}
	if dnsState(t, b).Rules[0].Remark != "a" {
		t.Fatal("lost confirmation")
	}
}

func TestSyncProtectsMissingAndIncompleteConfig(t *testing.T) {
	dir := newDirectory(t)
	m := dir.dnsRouter(t)
	s := dnsState(t, m)
	f := dnsrules.Subscription{Name: "custom", URL: "https://example.org/rules", Format: "auto", Action: "block"}
	if err := m.dns.Edit(t.Context(), s.SubscriptionsRevision, f, false); err != nil {
		t.Fatal(err)
	}
	j := m.Job(webdav.Subscriptions)
	run(t, j, "enable")
	original := dir.files["dns-subscriptions.json"]
	cfg := m.device.(*dnsDevice).root
	journal := filepath.Join(cfg, "transaction.json")
	if err := os.WriteFile(journal, []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.Auto(t.Context()); err == nil {
		t.Fatal("uploaded unfinished edit")
	}
	if err := os.Rename(journal, journal+".saved"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg, "config.json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := j.Auto(t.Context()); err == nil || dir.files["dns-subscriptions.json"] != original {
		t.Fatal("propagated missing config", err)
	}
}

func TestSyncProtectsDisabledRulesWhenConfigMissing(t *testing.T) {
	dir := newDirectory(t)
	m := dir.dnsRouter(t)
	ctx := t.Context()
	row := dnsrules.Rule{Name: "ads.example", Action: "block", Match: "suffix", Enabled: false}
	if err := m.dns.SetRules(ctx, dnsState(t, m).Revision, []dnsrules.Rule{row}); err != nil {
		t.Fatal(err)
	}
	j := m.Job(webdav.Hosts)
	run(t, j, "enable")
	original := dir.files["hosts.json"]
	if !strings.Contains(original, row.Name) {
		t.Fatal(original)
	}
	path := filepath.Join(m.device.(*dnsDevice).root, "config.json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := j.Auto(ctx); err == nil || dir.files["hosts.json"] != original {
		t.Fatal("propagated missing rule", err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if err := j.Auto(ctx); err != nil || dir.files["hosts.json"] != original {
		t.Fatal("retry after restore", err)
	}
}
