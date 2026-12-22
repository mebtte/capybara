package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRuleSyncRollback(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	const other = "13 2 * * * /usr/bin/other\n"
	s.writeTable(t, other)
	s.fail = func(action string) bool { return action == "start" }
	before := s.ruleSchedule(t, false, "stopped")
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, before); !errors.Is(err, ErrCronStopped) || errors.Is(err, ErrRuleSyncPending) || s.enabled || s.running {
		t.Fatal(err, s.changes)
	}
	s.checkTable(t, other)
	s.fail = nil
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, before); err != nil {
		t.Fatal("retry", err)
	}
	// 停用时重载失败, 回滚重载再次失败. 重试时服务与任务表恢复到停用前状态.
	s.fail = func(action string) bool { return action == "reload" }
	if err := s.client.SetRuleSyncSchedule(ctx, false, false, s.ruleSchedule(t, true, "")); !errors.Is(err, ErrRuleSyncPending) || !errors.Is(err, ErrCronRollback) {
		t.Fatal(err, s.changes)
	}
	s.ruleSchedule(t, true, "pending")
	s.fail = nil
	if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, other+rulesCommand.line()+"\n")
	s.ruleSchedule(t, true, "")
}

func TestRuleSyncInterrupted(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	const other = "13 2 * * * /usr/bin/other\n"
	// 首次写入前退出, 下次检查保留旧任务表.
	r := ruleSyncRecord{Command: rulesCommand, Original: Revision(""), After: true}
	if err := s.saveRuleSync(r); err != nil {
		t.Fatal(err)
	}
	if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil || len(s.changes) != 0 {
		t.Fatal(err, s.changes)
	}
	// 切换任务表后退出. 恢复时服务暂不可用, 第二次在设置自启后中断.
	if err := s.saveRuleSync(r); err != nil {
		t.Fatal(err)
	}
	s.writeTable(t, rulesCommand.line()+"\n"+other)
	if ok, err := s.client.RuleSyncEnabled(false); ok || !errors.Is(err, ErrRuleSyncPending) {
		t.Fatal(ok, err)
	}
	s.missing = true
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronMissing) {
		t.Fatal(err)
	}
	s.missing = false
	s.fail = func(action string) bool { return action == "start" }
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronStopped) || !s.enabled {
		t.Fatal(err, s.changes)
	}
	s.fail = nil
	for range 2 {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(s.changes, []string{"enable", "start", "start"}) {
		t.Fatal(s.changes)
	}
	s.checkTable(t, rulesCommand.line()+"\n"+other)
	s.ruleSchedule(t, true, "")
}

func TestRuleSyncRecoveryProtectsEdits(t *testing.T) {
	s := newTestCron(t)
	r := ruleSyncRecord{Command: rulesCommand, Before: true, After: true, Original: Revision(rulesCommand.line())}
	if err := s.saveRuleSync(r); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{rulesCommand.line() + " edited", "# removed"} {
		s.writeTable(t, body)
		if err := s.client.RecoverRuleSyncSchedule(t.Context()); !errors.Is(err, ErrCronConflict) || len(s.changes) != 0 {
			t.Fatal(err, s.changes)
		}
		s.checkTable(t, body)
	}
	s.writeTable(t, rulesCommand.line())
	// 恢复记录进入清理阶段后, 尊重管理员后续手工停用的服务.
	dir := filepath.Dir(s.path)
	if err := os.Rename(filepath.Join(dir, ruleSyncJournal), filepath.Join(dir, ruleSyncCleanup)); err != nil {
		t.Fatal(err)
	}
	if err := s.client.RecoverRuleSyncSchedule(t.Context()); err != nil || s.running || s.enabled {
		t.Fatal(err, s.changes)
	}
	s.ruleSchedule(t, true, "stopped")
	if err := os.WriteFile(filepath.Join(dir, ruleSyncJournal), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.client.RecoverRuleSyncSchedule(t.Context()); !errors.Is(err, ErrCronConflict) || len(s.changes) != 0 {
		t.Fatal(err, s.changes)
	}
}

func TestRuleSyncHostsRecovery(t *testing.T) {
	s := newTestCron(t)
	s.enabled, s.running = true, true
	original := rulesCommand.line() + "\n"
	r := ruleSyncRecord{Command: hostsCommand, After: true, Original: Revision(original), Enabled: true, Running: true}
	if err := s.saveRuleSync(r); err != nil {
		t.Fatal(err)
	}
	updated := original + hostsCommand.line() + "\n"
	s.writeTable(t, updated)
	if enabled, err := s.client.RuleSyncEnabled(true); enabled || !errors.Is(err, ErrRuleSyncPending) {
		t.Fatal(enabled, err)
	}
	if enabled, err := s.client.RuleSyncEnabled(false); !enabled || err != nil {
		t.Fatal("unrelated command", enabled, err)
	}
	// 下一次修改另一项开关时先恢复共用的计划事务.
	if err := s.client.SetRuleSyncSchedule(t.Context(), false, false, s.ruleSchedule(t, true, "")); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatal(s.changes)
	}
	s.checkTable(t, hostsCommand.line()+"\n")
	if enabled, err := s.client.RuleSyncEnabled(true); !enabled || err != nil {
		t.Fatal(enabled, err)
	}
}
