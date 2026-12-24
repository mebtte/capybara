package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestTaskBackupSchedule(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	state, err := s.client.TaskBackupSchedule(ctx)
	if err != nil || state.Enabled || state.Cron != "stopped" {
		t.Fatal(state, err)
	}
	// 仅核对本功能的原值, 保留同时编辑的管理员任务.
	const other = "30 2 * * * /usr/bin/other\n"
	const line = "7 0 * * * /usr/bin/capybara backup-tasks # capybara-backup-tasks-v1\n"
	s.writeTable(t, other)
	if err := s.client.SetTaskBackupSchedule(ctx, true, state.Revision); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, other+line)
	if !IsSyncCommand("backup-tasks") || IsSyncCommand("backup-tasks --force") {
		t.Fatal("unexpected backup command")
	}
	if err := s.client.SetTaskBackupSchedule(ctx, false, state.Revision); !errors.Is(err, ErrRuleSyncChanged) {
		t.Fatal("stale schedule", err)
	}
	if err := s.client.ReloadCronTimezone(ctx); err != nil || !slices.Equal(s.changes, []string{"enable", "start", "restart"}) {
		t.Fatal("timezone reload", err, s.changes)
	}
	now := time.Date(2026, 12, 22, 23, 47, 0, 0, time.FixedZone("UTC+05:45", 345*60))
	if got := backupTasksCommand.defaultPlan().next(now); got != now.Add(20*time.Minute).Unix() {
		t.Fatal("unexpected preview", got)
	}
	state, err = s.client.TaskBackupSchedule(ctx)
	if err != nil || !state.Enabled || state.Cron != "" {
		t.Fatal(state, err)
	}
	s.writeTable(t, other+line+feedsCommand.line()+"\n")
	if err := s.client.SetTaskBackupSchedule(ctx, false, state.Revision); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, other+feedsCommand.line()+"\n")
	if enabled, err := s.client.TaskBackupEnabled(); err != nil || enabled {
		t.Fatal("stale invocation", enabled, err)
	}
}

func TestTaskBackupRecovery(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	before := hostsCommand.line() + "\n"
	r := ruleSyncRecord{Command: backupTasksCommand, After: true, Original: Revision(before)}
	if err := s.saveRuleSync(r); err != nil {
		t.Fatal(err)
	}
	after := before + backupTasksCommand.line() + "\n"
	s.writeTable(t, after)
	if enabled, err := s.client.TaskBackupEnabled(); enabled || !errors.Is(err, ErrRuleSyncPending) {
		t.Fatal(enabled, err)
	}
	if enabled, err := s.client.RuleSyncEnabled(true); err != nil || !enabled {
		t.Fatal("unrelated schedule", enabled, err)
	}
	s.fail = func(action string) bool { return action == "start" }
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronStopped) || !s.enabled {
		t.Fatal(err, s.changes)
	}
	s.fail = nil
	s.writeTable(t, after+backupTasksCommand.line()+"\n")
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronConflict) {
		t.Fatal("edited schedule", err)
	}
	s.checkTable(t, after+backupTasksCommand.line()+"\n")
	s.writeTable(t, after)
	for range 2 {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s.checkTable(t, after)
	if !slices.Equal(s.changes, []string{"enable", "start", "start"}) {
		t.Fatal(s.changes)
	}
}

func TestTaskBackupAfterServiceRemoval(t *testing.T) {
	panel := installedFixture(t)
	s := newTestCron(t)
	s.path = filepath.Join(panel.root, RootCrontabPath)
	s.client.timezoneCronPath = s.path
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		t.Fatal(err)
	}
	state, err := s.client.TaskBackupSchedule(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.client.SetTaskBackupSchedule(t.Context(), true, state.Revision); err != nil {
		t.Fatal(err)
	}
	panel.removeService(t)
	// 面板移除并重新开机后, 只靠保留的程序和 root 任务表即可读取开关.
	restarted := New()
	restarted.timezoneCronPath = s.path
	if ok, err := restarted.TaskBackupEnabled(); !ok || err != nil || !s.enabled {
		t.Fatal(ok, err)
	}
	if info, err := os.Stat(panel.program); err != nil || info.Mode().Perm()&0111 == 0 {
		t.Fatal("missing executor", err)
	}
}
