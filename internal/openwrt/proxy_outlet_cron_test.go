package openwrt

import (
	"errors"
	"slices"
	"testing"
)

func TestProxyOutletSyncPlan(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.enabled, s.running = true, true
	const cmd = "sync-proxy-outlets"
	initial, err := s.client.ProxyOutletSyncSchedule(ctx)
	if err != nil || initial.Enabled || initial.Plan != (SyncPlan{"daily", "00:09", 0}) {
		t.Fatal(initial, err)
	}
	if !IsSyncCommand(cmd) || IsSyncCommand(cmd+" --force") {
		t.Fatal("unexpected command registration")
	}
	// 其他计划的修改与代理出口的开关独立.
	other := rulesCommand.line() + "\n"
	s.writeTable(t, other)
	if err := s.client.SetSyncPlan(ctx, cmd, true, initial.Plan, initial.Revision); err != nil {
		t.Fatal(err)
	}
	const line = "9 0 * * * /usr/bin/capybara sync-proxy-outlets # capybara-sync-proxy-outlets-v2 daily 00:09 0\n"
	s.checkTable(t, other+line)
	if !hasSyncSchedule(line) {
		t.Fatal("missing schedule for timezone reload")
	}
	if err := s.client.SetSyncPlan(ctx, cmd, false, initial.Plan, initial.Revision); !errors.Is(err, ErrRuleSyncChanged) {
		t.Fatal("stale change", err)
	}
	active, err := s.client.ProxyOutletSyncSchedule(ctx)
	if err != nil || !active.Enabled || active.Plan != initial.Plan {
		t.Fatal(active, err)
	}
	plan := SyncPlan{"week", "08:30", 2}
	if err := s.client.SetSyncPlan(ctx, cmd, true, plan, active.Revision); err != nil {
		t.Fatal(err)
	}
	const note = "# capybara-sync-proxy-outlets-v2 week 08:30 2\n"
	s.checkTable(t, other+"30 8 * * 2 /usr/bin/capybara sync-proxy-outlets "+note)
	worker := New()
	worker.timezoneCronPath = s.path
	if enabled, err := worker.ProxyOutletSyncEnabled(); err != nil || !enabled {
		t.Fatal(enabled, err)
	}
	current, err := s.client.ProxyOutletSyncSchedule(ctx)
	if err != nil || !current.Enabled || current.Plan != plan {
		t.Fatal(current, err)
	}
	if err := s.client.SetSyncPlan(ctx, cmd, false, plan, current.Revision); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, other+note)
	if enabled, err := worker.ProxyOutletSyncEnabled(); err != nil || enabled {
		t.Fatal("late trigger", enabled, err)
	}
}

func TestProxyOutletSyncRecovery(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.enabled, s.running = true, true
	line := outletsCommand.planLine(SyncPlan{"hour", "00:15", 0}, true)
	original := rulesCommand.line() + "\n"
	if err := s.saveRuleSync(ruleSyncRecord{
		Command: outletsCommand, After: true, Enabled: true, Running: true,
		BeforeLine: Revision(""), AfterLine: Revision(line), Original: Revision(original),
	}); err != nil {
		t.Fatal(err)
	}
	// 模拟已替换任务表、尚未重载 cron 时重启. 其他计划照常读取.
	s.writeTable(t, original+line+"\n")
	if on, err := s.client.ProxyOutletSyncEnabled(); on || !errors.Is(err, ErrRuleSyncPending) {
		t.Fatal("early trigger", on, err)
	}
	if on, err := s.client.RuleSyncEnabled(false); !on || err != nil {
		t.Fatal("independent rule sync", on, err)
	}
	for range 2 {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if on, err := s.client.ProxyOutletSyncEnabled(); !on || err != nil || !slices.Equal(s.changes, []string{"reload"}) {
		t.Fatal(on, err, s.changes)
	}
	s.checkTable(t, original+line+"\n")
}
