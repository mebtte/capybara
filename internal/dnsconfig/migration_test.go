package dnsconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/dnsrules"
	"capybara/internal/dnsstats/model"
	"capybara/internal/layout"
)

func TestMigrationWithPendingRules(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, layout.Dir), 0755); err != nil {
		t.Fatal(err)
	}
	d := &router{}
	apply := func(context.Context, bool) error {
		if d.fail {
			return errors.New("interrupted")
		}
		return nil
	}
	m := New(filepath.Join(root, layout.LegacyDNS), d, nil, apply)
	before := state(t, m)
	rev, _, err := m.Enhanced(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := m.Enhanced(ctx, rev, true)
	if err != nil {
		t.Fatal(err)
	}
	d.fail = true
	block := dnsrules.Rule{Name: "ads.test", Action: "block", Match: "suffix", Enabled: true}
	if err := m.SetRules(ctx, before.Revision, []dnsrules.Rule{block}); !errors.Is(err, ErrApply) || !m.Pending() {
		t.Fatal(err)
	}
	// 目录切换后继续恢复原事务, 再次中断仍保留快照和统计开关.
	if err := layout.PrepareService(root, layout.DNS); err != nil {
		t.Fatal(err)
	}
	current := New(filepath.Join(root, Root), d, nil, apply)
	if err := current.Recover(ctx); err == nil || !current.Pending() {
		t.Fatal(err)
	}
	d.fail = false
	for range 2 {
		if err := current.Recover(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if current.Pending() || state(t, current).Revision != before.Revision {
		t.Fatal("迁移后的 DNS 规则恢复异常")
	}
	if body, err := os.ReadFile(filepath.Join(root, model.EnhancedPath)); err != nil || string(body) != token {
		t.Fatal(string(body), err)
	}
}
