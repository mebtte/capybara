package openwrt

import (
	"errors"
	"slices"
	"testing"
)

func TestSyncPlanConcurrent(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.enabled, s.running = true, true
	s.writeTable(t, rulesCommand.line()+"\n")
	expected := s.ruleSchedule(t, true, "")
	plans := []SyncPlan{{"hour", "00:00", 0}, {"week", "22:30", 5}}
	result := make(chan error, 2)
	for _, plan := range plans {
		go func() {
			result <- s.client.SetSyncPlan(ctx, "sync-rules", true, plan, expected)
		}()
	}
	failures := 0
	for range plans {
		if err := <-result; errors.Is(err, ErrRuleSyncChanged) {
			failures++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	state, err := s.client.RuleSyncSchedule(ctx, false)
	if failures != 1 || err != nil || !slices.Contains(plans, state.Plan) || state.Revision == expected {
		t.Fatal("concurrent plan", failures, state, err)
	}
	// 确认最新版本后再改为整点. 新版的整点计划经过启动恢复仍按小时执行.
	if err := s.client.SetSyncPlan(ctx, "sync-rules", true, plans[0], state.Revision); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s.checkTable(t, "0 * * * * /usr/bin/capybara sync-rules # capybara-sync-rules-v2 hour 00:00 0\n")
	s.ruleSchedule(t, true, "")
}

func TestSyncPlanRecovery(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.enabled, s.running = true, true
	old := backupTasksCommand.line()
	line := backupTasksCommand.planLine(SyncPlan{"hour", "00:07", 0}, true)
	r := ruleSyncRecord{
		Command: backupTasksCommand, Before: true, After: true, Running: true, Enabled: true,
		Original: Revision(old), BeforeLine: Revision(old), AfterLine: Revision(line),
	}
	// 修改周期的开关前后一致. 在任务表替换前退出, 恢复时保留原周期.
	s.writeTable(t, old)
	if err := s.saveRuleSync(r); err != nil {
		t.Fatal(err)
	}
	if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, old)
	s.changes = nil
	// 切换周期后在重载前退出. 重试失败后保留管理员的新计划, 核对通过再恢复.
	if err := s.saveRuleSync(r); err != nil {
		t.Fatal(err)
	}
	s.writeTable(t, line)
	if ok, err := s.client.TaskBackupEnabled(); ok || !errors.Is(err, ErrRuleSyncPending) {
		t.Fatal("premature trigger", ok, err)
	}
	s.fail = func(action string) bool { return action == "reload" }
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronStopped) {
		t.Fatal(err)
	}
	s.fail = nil
	admin := backupTasksCommand.planLine(SyncPlan{"week", "12:05", 1}, true)
	s.writeTable(t, admin)
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronConflict) {
		t.Fatal("unexpected recovery", err)
	}
	s.checkTable(t, admin)
	const other = "13 4 * * * echo keep\n"
	s.writeTable(t, other+line)
	for range 2 {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s.checkTable(t, other+line)
	if !slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatal(s.changes)
	}
	state, err := s.client.TaskBackupSchedule(ctx)
	if err != nil || !state.Enabled || state.Cron != "" || state.Plan != (SyncPlan{"hour", "00:07", 0}) {
		t.Fatal(state, err)
	}
}

func TestSyncPlanRollback(t *testing.T) {
	s := newTestCron(t)
	s.enabled, s.running = true, true
	old := hostsCommand.planLine(SyncPlan{"week", "07:30", 0}, true)
	s.writeTable(t, old)
	state, err := s.client.RuleSyncSchedule(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	err = s.client.SetSyncPlan(t.Context(), "sync-hosts", true, hostsCommand.defaultPlan(), state.Revision)
	if !errors.Is(err, ErrCronStopped) || errors.Is(err, ErrRuleSyncPending) || !slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatal(err, s.changes)
	}
	s.checkTable(t, old)
}

func TestSyncPlanPreservesPausedCron(t *testing.T) {
	for _, running := range []bool{false, true} {
		ctx := t.Context()
		s := newTestCron(t)
		s.running, s.enabled = running, false
		old := rulesCommand.line()
		s.writeTable(t, old)
		plan := SyncPlan{"week", "09:20", 4}
		if err := s.client.SetSyncPlan(ctx, "sync-rules", true, plan, s.ruleSchedule(t, true, "stopped")); err != nil {
			t.Fatal(err)
		}
		line := rulesCommand.planLine(plan, true)
		s.checkTable(t, line)
		// 模拟切换计划后进程中断, 修复同样只重载运行中的服务.
		if err := s.saveRuleSync(ruleSyncRecord{
			Command: rulesCommand, Before: true, After: true, Running: running,
			BeforeLine: Revision(old), AfterLine: Revision(line), Original: Revision(old),
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
		want := []string{}
		if running {
			want = []string{"reload", "reload"}
		}
		if s.enabled || s.running != running || !slices.Equal(s.changes, want) {
			t.Fatal("unexpected service change", s.changes)
		}
		// 显式修复使用原周期, 同时恢复服务和开机自启.
		if err := s.client.SetSyncPlan(ctx, "sync-rules", true, plan, s.ruleSchedule(t, true, "stopped")); err != nil {
			t.Fatal(err)
		}
		s.ruleSchedule(t, true, "")
		s.checkTable(t, line)
	}
}
