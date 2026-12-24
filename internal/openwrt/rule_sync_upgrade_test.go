package openwrt

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	hourlyRules = "0 * * * * /usr/bin/capybara sync-rules # capybara-sync-rules-v1\n"
	hourlyHosts = "0 * * * * /usr/bin/capybara sync-hosts # capybara-sync-hosts-v1\n"
	hourlyTasks = "7 * * * * /usr/bin/capybara backup-tasks # capybara-backup-tasks-v1\n"
)

func TestRuleSyncIntervals(t *testing.T) {
	zone := time.FixedZone("UTC+05:45", 345*60)
	now := time.Date(2026, 12, 31, 11, 47, 0, 0, zone)
	midnight := time.Date(2027, 1, 1, 0, 0, 0, 0, zone)
	for cmd, minute := range map[syncCommand]int{rulesCommand: 0, hostsCommand: 3, feedsCommand: 5, backupTasksCommand: 7, outletsCommand: 9} {
		plan := cmd.defaultPlan()
		next := midnight.Add(time.Duration(minute) * time.Minute)
		for _, from := range []time.Time{now, next.Add(-time.Minute)} {
			if got := plan.next(from); got != next.Unix() {
				t.Fatal("daily preview", cmd, from, got)
			}
		}
		if got := plan.next(next); got != next.AddDate(0, 0, 1).Unix() {
			t.Fatal("expected next day", cmd, got)
		}
	}
	if updateDNSCommand.defaultPlan().next(now) != now.Add(13*time.Minute).Unix() {
		t.Fatal("expected next hour for content updates")
	}
}

func TestRuleSyncUpgrade(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.running, s.enabled = true, true
	const extra = "30 12 * * * echo keep\n" +
		"0 * * * * /usr/bin/capybara sync-dns-subscriptions # capybara-sync-dns-subscriptions-v1\n" +
		"0 * * * * /usr/bin/capybara update-dns # capybara-update-dns-v1\n"
	s.writeTable(t, hourlyRules+extra+hourlyTasks+strings.TrimSuffix(hourlyHosts, "\n"))
	stale := s.ruleSchedule(t, true, "pending")
	for range 2 {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
	}
	want := rulesCommand.line() + "\n" + extra + backupTasksCommand.line() + "\n" + hostsCommand.line()
	s.checkTable(t, want)
	if !slices.Equal(s.changes, []string{"reload"}) {
		t.Fatal(s.changes)
	}
	// 旧任务迁移后, 新增的代理订阅与分组计划仍由用户手动开启.
	for _, cmd := range syncCommands {
		if on, err := s.client.syncEnabled(cmd); err != nil || on != (cmd != outletsCommand) {
			t.Fatal("after upgrade", cmd, on, err)
		}
	}
	if err := s.client.SetRuleSyncSchedule(ctx, false, false, stale); !errors.Is(err, ErrRuleSyncChanged) {
		t.Fatal("stale schedule", err)
	}
	if err := s.client.SetRuleSyncSchedule(ctx, false, false, s.ruleSchedule(t, true, "")); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, extra+backupTasksCommand.line()+"\n"+hostsCommand.line())
}

func TestRuleSyncUpgradePreservesEdits(t *testing.T) {
	for _, edited := range []string{
		"# " + hourlyRules, hourlyRules + hourlyRules, hourlyRules + rulesCommand.line() + "\n",
		strings.Replace(hourlyRules, "0 *", "15 *", 1),
	} {
		s := newTestCron(t)
		s.writeTable(t, edited+hourlyTasks)
		if err := s.client.RecoverRuleSyncSchedule(t.Context()); err != nil {
			t.Fatal(err)
		}
		s.checkTable(t, edited+backupTasksCommand.line()+"\n")
		s.ruleSchedule(t, false, "conflict")
		if s.enabled || s.running || len(s.changes) != 0 {
			t.Fatal("changed stopped cron", s.changes)
		}
	}
}

func TestRuleSyncUpgradeRetry(t *testing.T) {
	s := newTestCron(t)
	s.running = true
	ctx := t.Context()
	s.writeTable(t, hourlyHosts+hourlyRules)
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronStopped) {
		t.Fatal("reload failure", err)
	}
	s.checkTable(t, hourlyHosts+hourlyRules)
	s.ruleSchedule(t, true, "pending")
	// 失败后管理员移除域名同步并添加其它任务. 自动重试和手动重试只迁移剩余的计划.
	const other = "17 1 * * * echo keep\n"
	s.writeTable(t, hourlyRules+other)
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.client.RecoverRuleSyncSchedule(ctx) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	s.checkTable(t, rulesCommand.line()+"\n"+other)
	if !slices.Equal(s.changes, []string{"reload", "reload", "reload"}) || s.enabled {
		t.Fatal(s.changes)
	}
}

func TestRuleSyncUpgradeDuringAdminEdit(t *testing.T) {
	s := newTestCron(t)
	s.running, s.enabled = true, true
	s.writeTable(t, hourlyRules)
	const other = "10 3 * * * echo other\n"
	s.fail = func(action string) bool {
		if action == "reload" {
			s.writeTable(t, rulesCommand.line()+"\n"+other)
		}
		return false
	}
	if err := s.client.RecoverRuleSyncSchedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, rulesCommand.line()+"\n"+other)
	s.ruleSchedule(t, true, "")
}

func TestRuleSyncUpgradeInterrupted(t *testing.T) {
	s := newTestCron(t)
	s.running, s.enabled = true, true
	ctx := t.Context()
	// 旧版已写入开关但尚未确认 cron. 清理原事务后继续迁移.
	if err := s.saveRuleSync(ruleSyncRecord{Command: hostsCommand, After: true, Original: Revision("")}); err != nil {
		t.Fatal(err)
	}
	s.writeTable(t, hourlyHosts)
	if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, hostsCommand.line()+"\n")

	// 任务表已切换, 在重载前退出. 重试重载再次失败后仍可继续恢复.
	if err := s.saveRuleSync(ruleSyncRecord{Daily: true, Original: Revision(hourlyHosts)}); err != nil {
		t.Fatal(err)
	}
	table := hostsCommand.line() + "\n" + feedsCommand.line() + "\n"
	s.writeTable(t, table)
	s.changes = nil
	s.fail = func(action string) bool { return action == "reload" }
	if err := s.client.RecoverRuleSyncSchedule(ctx); !errors.Is(err, ErrCronStopped) {
		t.Fatal(err)
	}
	if ok, err := s.client.RuleSyncEnabled(true); ok || !errors.Is(err, ErrRuleSyncPending) {
		t.Fatal("stale cron invocation", ok, err)
	}
	if ok, err := s.client.SubscriptionSyncEnabled(); !ok || err != nil {
		t.Fatal("independent subscription", ok, err)
	}
	s.fail = nil
	for range 2 {
		if err := s.client.RecoverRuleSyncSchedule(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s.checkTable(t, table)
	if !slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatal(s.changes)
	}
}
