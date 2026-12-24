package openwrt

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSyncPlanValidation(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	version := s.ruleSchedule(t, false, "stopped")
	for _, invalid := range []SyncPlan{
		{}, {"cron", "00:00", 0}, {"month", "00:00", 1}, {"daily", "10:20", 1},
		{"hour", "01:00", 0}, {"hour", "00:60", 0}, {"hour", "00:00", 1},
		{"week", "2:05", 0}, {"week", "24:00", 6}, {"week", "10:00", -1}, {"week", "10:00", 7},
		{"daily", "00:00\n", 0}, {"week\n", "00:00", 2},
	} {
		if invalid.Valid() || !errors.Is(s.client.SetSyncPlan(ctx, "sync-rules", true, invalid, version), ErrCronConflict) {
			t.Fatal("invalid plan accepted", invalid)
		}
	}
	for _, cmd := range []string{"update-dns", "sync-rules --extra", "custom"} {
		if err := s.client.SetSyncPlan(ctx, cmd, true, rulesCommand.defaultPlan(), version); !errors.Is(err, ErrCronConflict) {
			t.Fatal("accepted command", cmd, err)
		}
	}
	s.checkTable(t, "")
	if len(s.changes) > 0 {
		t.Fatal(s.changes)
	}
}

func TestSyncPlanPreview(t *testing.T) {
	now := time.Date(2026, 12, 27, 23, 58, 0, 0, time.FixedZone("UTC+05:45", 345*60))
	for _, tc := range []struct {
		plan SyncPlan
		cron string
		wait time.Duration
	}{
		{SyncPlan{"hour", "00:59", 0}, "59 * * * *", time.Minute},
		{SyncPlan{"hour", "00:58", 0}, "58 * * * *", time.Hour},
		{SyncPlan{"daily", "00:01", 0}, "1 0 * * *", 3 * time.Minute},
		{SyncPlan{"week", "00:01", 1}, "1 0 * * 1", 3 * time.Minute},
		{SyncPlan{"week", "23:58", 0}, "58 23 * * 0", 7 * 24 * time.Hour},
	} {
		if !tc.plan.Valid() || tc.plan.expression() != tc.cron || tc.plan.next(now) != now.Add(tc.wait).Unix() {
			t.Fatal("unexpected plan", tc.plan, tc.plan.expression(), tc.plan.next(now))
		}
	}
}

func TestSyncPlanManualAndAutomatic(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	const other = "30 2 * * * echo keep\n"
	s.writeTable(t, other)
	plan := SyncPlan{"week", "13:45", 6}
	initial := s.ruleSchedule(t, false, "stopped")
	if err := s.client.SetSyncPlan(ctx, "sync-rules", false, plan, initial); err != nil {
		t.Fatal(err)
	}
	const note = "# capybara-sync-rules-v2 week 13:45 6\n"
	s.checkTable(t, other+note)
	state, err := s.client.RuleSyncSchedule(ctx, false)
	if err != nil || state.Plan != plan || state.Enabled || state.NextAt != 0 || state.Revision == initial {
		t.Fatal("manual plan", state, err)
	}
	if err := s.client.ReloadCronTimezone(ctx); err != nil || len(s.changes) != 0 || hasSyncSchedule(other+note) {
		t.Fatal("manual plan affected cron", err, s.changes)
	}
	if err := s.client.SetSyncPlan(ctx, "sync-rules", true, plan, initial); !errors.Is(err, ErrRuleSyncChanged) {
		t.Fatal("accepted stale version", err)
	}
	// 另一组计划变化时仍可按本条版本开启.
	otherJobs := other + note + updateDNSCommand.line() + "\n"
	s.writeTable(t, otherJobs)
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, state.Revision); err != nil {
		t.Fatal(err)
	}
	const active = "45 13 * * 6 /usr/bin/capybara sync-rules " + note
	s.checkTable(t, other+active+updateDNSCommand.line()+"\n")
	if !slices.Equal(s.changes, []string{"enable", "start"}) || !hasSyncSchedule(active) {
		t.Fatal(s.changes)
	}
	// 独立进程重启后直接从任务表读取开关. 关闭后, 迟到的触发也能读到最新状态.
	restarted := New()
	restarted.timezoneCronPath = s.path
	if ok, err := restarted.RuleSyncEnabled(false); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.client.SetSyncPlan(ctx, "sync-rules", false, plan, s.ruleSchedule(t, true, "")); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, otherJobs)
	if ok, err := restarted.RuleSyncEnabled(false); err != nil || ok {
		t.Fatal(ok, err)
	}
	if err := s.client.SetSyncPlan(ctx, "sync-rules", false, rulesCommand.defaultPlan(), s.ruleSchedule(t, false, "")); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, other+updateDNSCommand.line()+"\n")
	if !slices.Equal(s.changes, []string{"enable", "start", "reload"}) {
		t.Fatal(s.changes)
	}
}

func TestSyncPlanSubscriptionUpgrade(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.enabled, s.running = true, true
	initial, err := s.client.SubscriptionSyncSchedule(ctx)
	if err != nil || initial.Plan != (SyncPlan{"daily", "00:05", 0}) {
		t.Fatal(initial, err)
	}
	if err := s.client.SetSyncPlan(ctx, "sync-dns-subscriptions", true, initial.Plan, initial.Revision); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, "5 0 * * * /usr/bin/capybara sync-dns-subscriptions # capybara-sync-dns-subscriptions-v2 daily 00:05 0\n")
	// 已启用的旧版订阅依然使用每小时计划. 停用和重新启用均保留该周期.
	const old = "0 * * * * /usr/bin/capybara sync-dns-subscriptions # capybara-sync-dns-subscriptions-v1\n"
	s.writeTable(t, old)
	for _, enabled := range []bool{true, false, true} {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := s.client.SubscriptionSyncSchedule(ctx)
		if err != nil || got.Plan != (SyncPlan{"hour", "00:00", 0}) || got.Cron != "" || got.Enabled != enabled {
			t.Fatal(got, err)
		}
		if err := s.client.SetSubscriptionSyncSchedule(ctx, !enabled, got.Revision); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSyncPlanProtectEdits(t *testing.T) {
	s := newTestCron(t)
	const active = "59 * * * * /usr/bin/capybara sync-rules # capybara-sync-rules-v2 hour 00:59 0"
	for _, body := range []string{
		"# " + active, active + "\n" + active, active + "\n# capybara-sync-rules-v2 week 10:00 3",
		strings.Replace(active, "59 *", "40 *", 1), strings.Replace(active, "sync-rules #", "sync-rules extra #", 1),
		strings.Replace(active, "hour", "daily", 1), "# capybara-sync-rules-v2 daily 25:00 0",
	} {
		s.writeTable(t, body)
		state, err := s.client.RuleSyncSchedule(t.Context(), false)
		if err != nil || state.Cron != "conflict" || state.Enabled || !state.Plan.Valid() {
			t.Fatal(state, err)
		}
		if err := s.client.SetSyncPlan(t.Context(), "sync-rules", true, state.Plan, state.Revision); !errors.Is(err, ErrCronConflict) {
			t.Fatal(err)
		}
		s.checkTable(t, body)
	}
}
