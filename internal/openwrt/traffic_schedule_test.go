package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"capybara/internal/store"
)

func TestTrafficManaged(t *testing.T) {
	c := New()
	for _, path := range []string{"", filepath.Join(t.TempDir(), "missing.db")} {
		if issue, err := c.TrafficSchedule(t.Context(), path, true, ""); issue.Reason != "config" || err != nil {
			t.Fatal("missing database", issue, err)
		}
	}
	for _, tc := range []struct {
		config  string
		managed bool
		reason  string
	}{
		{"", false, ""},
		{`{"dir":"/etc/nlbwmon-data","interval":"2020-01-01/1","generations":"0"}`, true, ""},
		{`{"dir":"/etc/nlbwmon-daily","interval":"2020-01-01/1","generations":"0"}`, true, ""},
		{`{"dir":"/etc/nlbwmon-data","interval":"2020-01-01/1","generations":"10"}`, false, "config"},
		{`{"dir":"/etc/nlbwmon-data","interval":"1","generations":"0"}`, false, ""},
		{`{"dir":"/mnt/custom","interval":"2020-01-01/1","generations":"0"}`, false, ""},
		{"invalid", false, "unavailable"},
	} {
		s := newTestCron(t)
		nlbw := nlbwClient(t, tc.config, "/usr/bin/ucode", "-e", trafficScheduleCode)
		stat, run := s.client.stat, s.client.run
		s.client.stat = func(path string) (os.FileInfo, error) {
			if path == nlbwPath {
				if tc.config == "" {
					return nil, os.ErrNotExist
				}
				return nlbw.stat(path)
			}
			return stat(path)
		}
		s.client.run = func(cmd *exec.Cmd) error {
			if cmd.Path == "/usr/bin/ucode" {
				return nlbw.run(cmd)
			}
			return run(cmd)
		}
		issue, err := s.scheduleTraffic(t.Context(), store.DefaultPath, true, "")
		if issue.Reason != tc.reason || (err != nil) != (tc.reason == "unavailable") || ValidRevision(issue.Revision) != (tc.reason != "") {
			t.Fatal(tc.config, issue, err)
		}
		file, err := readCronFile(s.path)
		if err != nil || !sampleCommand.present(file.body) || archiveCommand.present(file.body) != tc.managed {
			t.Fatal(tc.config, file, err)
		}
	}
}

func TestTrafficScheduleCheckAndRepair(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	target := archiveTarget{Path: store.DefaultPath, Dir: testDirectory}
	check := func(reason string) ArchiveSchedule {
		t.Helper()
		before := len(s.changes)
		issue, err := s.ensureTraffic(ctx, target, false, "")
		if err != nil || issue.Reason != reason || len(s.changes) != before || ValidRevision(issue.Revision) != (reason != "") {
			t.Fatal(reason, issue, err, s.changes)
		}
		return issue
	}
	absent := check("absent")
	if _, err := os.Stat(s.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read changed crontab", err)
	}
	if err := os.WriteFile(s.path, []byte(managedTrafficJobs(store.DefaultPath)), 0600); err != nil {
		t.Fatal(err)
	}
	stopped := check("stopped")
	if current, err := s.ensureTraffic(ctx, target, true, absent.Revision); current != stopped || err != ErrTrafficSetupChanged {
		t.Fatal("stale plan", current, err)
	}
	s.running = true
	disabled := check("disabled")
	if current, err := s.ensureTraffic(ctx, target, true, stopped.Revision); current != disabled || err != ErrTrafficSetupChanged {
		t.Fatal("stale service state", current, err)
	}
	if issue, err := s.ensureTraffic(ctx, target, true, disabled.Revision); err != nil || issue != (ArchiveSchedule{}) {
		t.Fatal("repair", issue, err)
	}
	check("")
	if issue, err := s.ensureTraffic(ctx, target, true, stopped.Revision); err != nil || issue != (ArchiveSchedule{}) || !slices.Equal(s.changes, []string{"enable"}) {
		t.Fatal("already healthy", issue, err, s.changes)
	}
}

func TestTrafficScheduleRetry(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	target := archiveTarget{Path: store.DefaultPath, Dir: testDirectory}
	s.running, s.enabled = true, true
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	failed, err := s.ensureTraffic(ctx, target, true, "")
	if failed.Reason != "apply" || err != ErrCronStopped {
		t.Fatal(failed, err)
	}
	s.changes = nil
	// 等待重试期间的目录变更或人工改写必须重新确认. 无关任务的变动可保留并继续.
	for _, changed := range []archiveTarget{{Path: store.DefaultPath, Dir: "/etc/nlbwmon-daily"}, {Path: "/etc/other.db", Dir: testDirectory}} {
		if current, err := s.ensureTraffic(ctx, changed, true, failed.Revision); current.Revision == failed.Revision || err != ErrTrafficSetupChanged {
			t.Fatal("stale target", current, err)
		}
	}
	const other = "0 11 * * * /usr/bin/other\n"
	for _, line := range []string{"# " + archiveCommand.line(target.Path), archiveCommand.line("/etc/other.db")} {
		body := other + line + "\n"
		if err := os.WriteFile(s.path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		conflict, err := s.ensureTraffic(ctx, target, true, failed.Revision)
		if err != ErrTrafficSetupChanged || conflict.Reason != "conflict" {
			t.Fatal(conflict, err)
		}
		if now, err := s.ensureTraffic(ctx, target, true, conflict.Revision); err != nil || now != conflict {
			t.Fatal("edited task changed", now, err)
		}
		if got, err := os.ReadFile(s.path); err != nil || string(got) != body || len(s.changes) != 0 {
			t.Fatal("changed external schedule", err, s.changes)
		}
	}
	if err := os.WriteFile(s.path, []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	if issue, err := s.ensureTraffic(ctx, target, true, failed.Revision); err != nil || issue.Reason != "" {
		t.Fatal("retry", issue, err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != other+managedTrafficJobs(target.Path) {
		t.Fatal("lost unrelated task", err)
	}
}

func TestTrafficScheduleConcurrentUnrelatedEdit(t *testing.T) {
	s := newTestCron(t)
	target := archiveTarget{Path: store.DefaultPath, Dir: testDirectory}
	const other = "0 11 * * * /usr/bin/other\n"
	// 读取原任务表之后, 在检查 cron 状态时模拟管理员提交了其他任务.
	stat := s.client.stat
	s.client.stat = func(path string) (os.FileInfo, error) {
		s.client.stat = stat
		if err := os.WriteFile(s.path, []byte(other), 0600); err != nil {
			t.Fatal(err)
		}
		return stat(path)
	}
	failed, err := s.ensureTraffic(t.Context(), target, true, "")
	if failed.Reason != "apply" || !errors.Is(err, ErrCronConflict) || len(s.changes) > 0 {
		t.Fatal("expected retryable write conflict", failed, err, s.changes)
	}
	if issue, err := s.ensureTraffic(t.Context(), target, true, failed.Revision); err != nil || issue.Reason != "" {
		t.Fatal("retry", issue, err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != other+managedTrafficJobs(target.Path) {
		t.Fatal("concurrent edit lost", err)
	}
}

func TestTrafficScheduleTimeout(t *testing.T) {
	s := newTestCron(t)
	ctx, cancel := context.WithTimeout(t.Context(), -time.Second)
	defer cancel()
	target := archiveTarget{Path: store.DefaultPath, Dir: testDirectory}
	issue, err := s.ensureTraffic(ctx, target, true, "")
	if issue.Reason != "timeout" || !ValidRevision(issue.Revision) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(issue, err)
	}
	if current, err := s.ensureTraffic(t.Context(), target, true, issue.Revision); err != ErrTrafficSetupChanged || current.Reason != "absent" || len(s.changes) != 0 {
		t.Fatal("incomplete snapshot was accepted", current, err)
	}
}

func TestTrafficScheduleRollbackFailure(t *testing.T) {
	s := newTestCron(t)
	s.running, s.enabled = true, true
	s.fail = func(action string) bool { return action == "reload" }
	target := archiveTarget{Path: store.DefaultPath, Dir: testDirectory}
	issue, err := s.ensureTraffic(t.Context(), target, true, "")
	if err != ErrCronRollback || issue.Reason != "rollback" || !ValidRevision(issue.Revision) {
		t.Fatal("rollback", issue, err)
	}
	// 只读复核失败现场. 确认当前缺少归档任务后才执行新的修复.
	s.fail, s.changes = nil, nil
	current, err := s.ensureTraffic(t.Context(), target, true, issue.Revision)
	if err != ErrTrafficSetupChanged || current.Reason != "absent" || len(s.changes) != 0 {
		t.Fatal("recheck", current, err, s.changes)
	}
	if now, err := s.ensureTraffic(t.Context(), target, true, current.Revision); err != nil || now.Reason != "" || !slices.Equal(s.changes, []string{"reload"}) {
		t.Fatal("repair", now, err, s.changes)
	}
}
