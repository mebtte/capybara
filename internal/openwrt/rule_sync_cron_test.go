package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"capybara/internal/layout"
	"capybara/internal/store"
)

func (s *testCron) ruleSchedule(t *testing.T, enabled bool, issue string) string {
	t.Helper()
	state, err := s.client.RuleSyncSchedule(t.Context(), false)
	if err != nil || state.Enabled != enabled || state.Cron != issue || !ValidRevision(state.Revision) {
		t.Fatal("unexpected schedule", state, err)
	}
	return state.Revision
}

func (s *testCron) writeTable(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(s.path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func (s *testCron) checkTable(t *testing.T, want string) {
	t.Helper()
	if got, err := readCronFile(s.path); err != nil || got.body != want {
		t.Fatal(got.body, err)
	}
}

func TestRuleSyncSchedule(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	initial := s.ruleSchedule(t, false, "stopped")
	const other = "5 1 * * * /usr/bin/other"
	s.writeTable(t, other)
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, initial); err != nil {
		t.Fatal(err)
	}
	const table = other + "\n0 0 * * * /usr/bin/capybara sync-rules # capybara-sync-rules-v1\n"
	s.checkTable(t, table)
	if ok, err := s.client.RuleSyncEnabled(false); !ok || err != nil {
		t.Fatal(ok, err)
	}
	enabled := s.ruleSchedule(t, true, "")
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, enabled); err != nil || !slices.Equal(s.changes, []string{"enable", "start"}) {
		t.Fatal("repeated start", err, s.changes)
	}
	if err := s.client.ReloadCronTimezone(ctx); err != nil {
		t.Fatal(err)
	}
	s.enabled, s.running = false, false
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, enabled); !errors.Is(err, ErrRuleSyncChanged) {
		t.Fatal("stale repair", err)
	}
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, s.ruleSchedule(t, true, "stopped")); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.changes, []string{"enable", "start", "restart", "enable", "start"}) {
		t.Fatal(s.changes)
	}
	// 同时维护的其它受管段仅影响任务表, 保留当前同步版本.
	extra := managedTrafficJobs(store.DefaultPath) + cronBlock(store.DefaultRebootPlan())
	s.writeTable(t, table+extra)
	if err := s.client.SetRuleSyncSchedule(ctx, false, false, enabled); err != nil || !s.running || !s.enabled || len(s.changes) != 6 || s.changes[5] != "reload" {
		t.Fatal(err, s.changes)
	}
	if ok, err := s.client.RuleSyncEnabled(false); ok || err != nil {
		t.Fatal("stale invocation", ok, err)
	}
	s.checkTable(t, other+"\n"+extra)
}

func TestRuleSyncHostsIndependentSchedule(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	s.running, s.enabled = true, true
	rules := s.ruleSchedule(t, false, "")
	hosts, err := s.client.RuleSyncSchedule(ctx, true)
	if err != nil || hosts.Enabled || hosts.Revision == rules {
		t.Fatal(hosts, err)
	}
	if err := s.client.SetRuleSyncSchedule(ctx, true, true, hosts.Revision); err != nil {
		t.Fatal(err)
	}
	const line = "3 0 * * * /usr/bin/capybara sync-hosts # capybara-sync-hosts-v1\n"
	s.checkTable(t, line)
	if err := s.client.ReloadCronTimezone(ctx); err != nil || !slices.Equal(s.changes, []string{"reload", "restart"}) {
		t.Fatal(err, s.changes)
	}
	hosts, err = s.client.RuleSyncSchedule(ctx, true)
	if err != nil || !hosts.Enabled || hosts.Cron != "" {
		t.Fatal(hosts, err)
	}
	if err := s.client.SetRuleSyncSchedule(ctx, false, true, rules); err != nil {
		t.Fatal("unrelated change", err)
	}
	s.checkTable(t, line+rulesCommand.line()+"\n")
	if err := s.client.SetRuleSyncSchedule(ctx, true, false, hosts.Revision); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, rulesCommand.line()+"\n")
	if enabled, err := s.client.RuleSyncEnabled(true); enabled || err != nil {
		t.Fatal(enabled, err)
	}
}

func TestRuleSyncScheduleMissing(t *testing.T) {
	s := newTestCron(t)
	s.missing = true
	if err := s.client.SetRuleSyncSchedule(t.Context(), false, true, s.ruleSchedule(t, false, "missing")); !errors.Is(err, ErrCronMissing) {
		t.Fatal(err)
	}
	s.writeTable(t, rulesCommand.line())
	if err := s.client.SetRuleSyncSchedule(t.Context(), false, false, s.ruleSchedule(t, true, "missing")); err != nil {
		t.Fatal(err)
	}
	s.checkTable(t, "")
	// 独立执行程序异常时仍让运行中的 cron 重新读取停用后的任务表.
	s.missing, s.running, s.enabled = false, true, true
	stat := s.client.stat
	s.client.stat = func(path string) (os.FileInfo, error) {
		if path == layout.Bin {
			return nil, os.ErrNotExist
		}
		return stat(path)
	}
	s.writeTable(t, rulesCommand.line())
	if err := s.client.SetRuleSyncSchedule(t.Context(), false, false, s.ruleSchedule(t, true, "missing")); err != nil || !slices.Equal(s.changes, []string{"reload"}) {
		t.Fatal(err, s.changes)
	}
}

func TestRuleSyncScheduleProtectEdits(t *testing.T) {
	s := newTestCron(t)
	for _, body := range []string{
		rulesCommand.line() + "\n" + rulesCommand.line(), "# " + rulesCommand.line(),
		strings.Replace(rulesCommand.line(), "-v1", "-v2", 1),
		strings.Replace(rulesCommand.line(), rulesCommand.defaultPlan().expression(), "15 * * * *", 1),
		rulesCommand.defaultPlan().expression() + " " + layout.Bin + " sync-rules",
		strings.Replace(rulesCommand.line(), layout.Bin+" sync-rules", "/usr/bin/other", 1),
	} {
		s.writeTable(t, body)
		if err := s.client.SetRuleSyncSchedule(t.Context(), false, false, s.ruleSchedule(t, false, "conflict")); !errors.Is(err, ErrCronConflict) {
			t.Fatal(err)
		}
		if ok, err := s.client.RuleSyncEnabled(false); ok || !errors.Is(err, ErrCronConflict) || len(s.changes) != 0 {
			t.Fatal(ok, err, s.changes)
		}
		s.checkTable(t, body)
	}
}

func TestRuleSyncScheduleConcurrent(t *testing.T) {
	s := newTestCron(t)
	s.enabled, s.running = true, true
	expected := s.ruleSchedule(t, false, "")
	ctx := t.Context()
	result := make(chan error, 3)
	for range 2 {
		go func() { result <- s.client.SetRuleSyncSchedule(ctx, false, true, expected) }()
	}
	p := store.RebootPlan{Time: "23:59", Days: []int{1, 7}, Enabled: true}
	go func() { result <- s.edit(ctx, store.DefaultRebootPlan(), p) }()
	conflicts := 0
	for range 3 {
		if err := <-result; errors.Is(err, ErrRuleSyncChanged) {
			conflicts++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if file, section, err := s.load(); err != nil || !section.plan.Equal(p) || conflicts != 1 || strings.Count(file.body, rulesCommand.line()) != 1 {
		t.Fatal(file.body, conflicts, err)
	}
}

func TestRuleSyncScheduleAfterServiceRemoval(t *testing.T) {
	panel := installedFixture(t)
	s := newTestCron(t)
	s.path = filepath.Join(panel.root, RootCrontabPath)
	s.client.timezoneCronPath = s.path
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := s.client.SetRuleSyncSchedule(t.Context(), false, true, s.ruleSchedule(t, false, "stopped")); err != nil {
		t.Fatal(err)
	}
	panel.removeService(t)
	if info, err := os.Stat(panel.program); err != nil || info.Mode().Perm()&0111 == 0 {
		t.Fatal("missing executor", err)
	}
	// 开机后由 crond 启动新进程, 从任务表重新读取开关.
	restarted := New()
	restarted.timezoneCronPath = s.path
	if ok, err := restarted.RuleSyncEnabled(false); !ok || err != nil || !s.enabled {
		t.Fatal(ok, err)
	}
	now := time.Date(2026, 12, 22, 23, 47, 0, 0, time.FixedZone("UTC+05:45", 345*60))
	if got := rulesCommand.defaultPlan().next(now); got != now.Add(13*time.Minute).Unix() {
		t.Fatal(got)
	}
}
