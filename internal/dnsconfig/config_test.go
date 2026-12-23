package dnsconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

type router struct {
	hosts                    []openwrt.Host
	scheduled, running, fail bool
}

func (r *router) Hosts(context.Context) ([]openwrt.Host, error) { return slices.Clone(r.hosts), nil }
func (r *router) SetHosts(_ context.Context, rev string, next []openwrt.Host) error {
	if openwrt.HostsRevision(r.hosts) != rev && !slices.Equal(next, r.hosts) {
		return openwrt.ErrHostsChanged
	}
	r.hosts = slices.Clone(next)
	return nil
}
func (r *router) SetDNSUpdates(_ context.Context, on bool) error { r.scheduled = on; return nil }
func fixture(t *testing.T) (*Manager, *router) {
	t.Helper()
	r := &router{}
	dir := filepath.Join(t.TempDir(), "dns")
	m := New(dir, r, nil, func(ctx context.Context, on bool) error {
		if r.fail {
			return errors.New("interrupted")
		}
		if on {
			if _, err := dnsrules.Load(filepath.Join(dir, "rules")); err != nil {
				return err
			}
		}
		r.running = on
		return nil
	})
	return m, r
}
func state(t *testing.T, m *Manager) State {
	t.Helper()
	s, err := m.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestHostsEditAndRecovery(t *testing.T) {
	ctx := t.Context()
	m, d := fixture(t)
	d.hosts = []openwrt.Host{{Name: "nas.home", IP: "192.168.1.11"}, {Name: "nas.home", IP: "fd00::1"}}
	original := state(t, m)
	if len(original.Rules) != 1 || original.Rules[0].IPv6 != "fd00::1" {
		t.Fatal(original.Rules)
	}
	block := dnsrules.Rule{Name: "ads.test", Action: "block", Match: "exact", Enabled: true}
	next := append(slices.Clone(original.Rules), block)
	next[0].Remark = "服务器"
	next[0].IPv4 = "192.168.1.12"
	d.fail = true
	if err := m.SetRules(ctx, original.Revision, next); !errors.Is(err, ErrApply) || !m.Pending() {
		t.Fatal(err)
	}
	if err := m.Recover(ctx); err == nil || !m.Pending() {
		t.Fatal(err)
	}
	d.fail = false
	for range 2 {
		if err := m.Recover(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if m.Pending() || state(t, m).Revision != original.Revision {
		t.Fatal("rollback failed")
	}
	if err := m.SetRules(ctx, original.Revision, next); err != nil || !d.running {
		t.Fatal(err)
	}
	if err := m.SetRules(ctx, original.Revision, original.Rules); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	current := state(t, m)
	if !slices.Equal(current.Rules, next) {
		t.Fatal(current.Rules)
	}
	if err := m.SetRules(ctx, current.Revision, original.Rules); err != nil || d.running {
		t.Fatal(err)
	}
}
func TestPendingPreservesAdministrator(t *testing.T) {
	m, d := fixture(t)
	s := state(t, m)
	block := dnsrules.Rule{Name: "ads.test", Action: "block", Match: "suffix", Enabled: true}
	d.fail = true
	if err := m.SetRules(t.Context(), s.Revision, []dnsrules.Rule{block}); err == nil {
		t.Fatal("unexpected success")
	}
	if err := os.WriteFile(m.path("rules"), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	d.fail = false
	if err := m.Recover(t.Context()); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(m.path("rules")); string(b) != "edited" {
		t.Fatal(string(b))
	}
}

func TestSubscriptionLifecycle(t *testing.T) {
	ctx := t.Context()
	m, d := fixture(t)
	initial := state(t, m)
	p := initial.Subscriptions[0].Subscription
	p.Enabled = true
	if err := m.Edit(ctx, initial.SubscriptionsRevision, p, false); err != nil || !d.scheduled {
		t.Fatal(err)
	}
	if err := m.Edit(ctx, initial.SubscriptionsRevision, p, false); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	calls := 0
	m.fetch = func(context.Context, dnsrules.FeedProxy, dnsrules.Subscription) ([]dnsrules.Rule, int, error) {
		calls++
		if calls > 1 {
			return nil, 0, errors.New("offline")
		}
		return []dnsrules.Rule{{Name: "ads.test", Match: "suffix", Action: "block", Enabled: true}}, 3, nil
	}
	// 订阅变更与手工规则分开校验.
	allow := dnsrules.Rule{Name: "allow.ads.test", Match: "exact", Action: "allow", Enabled: true}
	if err := m.SetRules(ctx, initial.Revision, []dnsrules.Rule{allow}); err != nil {
		t.Fatal(err)
	}
	if err := m.Auto(ctx, true); err != nil || !d.running {
		t.Fatal(err)
	}
	if err := m.Auto(ctx, false); err != nil || calls != 1 {
		t.Fatal(calls, err)
	}
	active := state(t, m)
	if active.Subscriptions[0].Count != 1 || active.Subscriptions[0].Ignored != 3 {
		t.Fatal(active.Subscriptions)
	}
	work, err := m.Start(ctx, active.SubscriptionsRevision, p.ID, false)
	if err != nil || work == nil {
		t.Fatal(err)
	}
	if _, err := m.Start(ctx, active.SubscriptionsRevision, p.ID, false); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if err := work(ctx); err != nil {
		t.Fatal(err)
	}
	stale := state(t, m)
	if stale.Subscriptions[0].Error != "offline" || stale.Subscriptions[0].UpdatedAt != active.Subscriptions[0].UpdatedAt {
		t.Fatal(stale)
	}
	if r, source, err := m.Explain(ctx, "z.ads.test"); err != nil || r.Action != "block" || source != p.Name {
		t.Fatal(r, source, err)
	}
	if r, _, _ := m.Explain(ctx, "allow.ads.test"); r.Action != "allow" {
		t.Fatal(r)
	}
	work, err = m.Start(ctx, active.SubscriptionsRevision, p.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	p.Enabled = false
	if err := m.Edit(ctx, active.SubscriptionsRevision, p, false); err != nil || d.scheduled {
		t.Fatal(err)
	}
	if err := work(ctx); !errors.Is(err, ErrChanged) || calls != 2 {
		t.Fatal(err, calls)
	}
	if r, _, _ := m.Explain(ctx, "z.ads.test"); r.Action != "default" {
		t.Fatal(r)
	}
}

func TestLegacySaveRetainsAdvancedRules(t *testing.T) {
	m, d := fixture(t)
	ctx := t.Context()
	block := dnsrules.Rule{Name: "test.example", Match: "suffix", Action: "block", Enabled: true}
	if err := m.SetRules(ctx, state(t, m).Revision, []dnsrules.Rule{block}); err != nil {
		t.Fatal(err)
	}
	hosts := []openwrt.Host{{Name: "www.test.example", IP: "fd00::2"}, {Name: "www.test.example", IP: "192.168.1.5"}}
	if err := m.SetHosts(ctx, openwrt.HostsRevision(nil), hosts); err != nil || !slices.Equal(hosts, d.hosts) {
		t.Fatal(err, d.hosts)
	}
	if err := m.SetHosts(ctx, openwrt.HostsRevision(hosts), nil); err != nil {
		t.Fatal(err)
	}
	x, err := dnsrules.Load(m.path("rules"))
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := x.Lookup("www.test.example"); r.Action != "block" {
		t.Fatal(r)
	}
}
