package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/update"
)

func TestRecoveryInstallationAfterCleanup(t *testing.T) {
	for _, cleanAt := range []int{1, 2} {
		t.Run(fmt.Sprintf("attempt%d", cleanAt), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHandler(t, &fakeRouter{}).(*api)
				defer h.WaitForSetup()
				clean, migrated := 0, 0
				h.runtime.FinishUpdate = func() error {
					clean++
					if clean < cleanAt {
						return errors.New("cleanup interrupted")
					}
					return nil
				}
				h.runtime.MigrateInstallation = func(context.Context) error {
					if clean != cleanAt {
						t.Error("migration before cleanup")
					}
					if h.activity.TryRLock() {
						h.activity.RUnlock()
						t.Error("migration requires exclusive access")
					}
					migrated++
					if migrated <= 2 {
						return errors.New("migration interrupted")
					}
					return nil
				}
				h.AdoptSystemConfig(t.Context())
				if cleanAt > 1 {
					time.Sleep(initialRetry)
					synctest.Wait()
				}
				for _, delay := range []time.Duration{initialRetry, 2 * initialRetry} {
					tasks := h.recoveryStatus().Tasks
					if len(tasks) != 1 || tasks[0] != (recoveryTask{ID: "installation", State: "waiting"}) {
						t.Fatal(tasks)
					}
					time.Sleep(delay)
					synctest.Wait()
				}
				if clean != cleanAt || migrated != 3 || len(h.recoveryStatus().Tasks) != 0 {
					t.Fatal(h.recoveryStatus(), clean, migrated)
				}
			})
		})
	}
}

func TestRecoveryInstallationManualRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		clean, migrated := 0, 0
		h.runtime.FinishUpdate = func() error {
			clean++
			if clean == 1 {
				return update.ErrCleanupConflict
			}
			return nil
		}
		h.runtime.MigrateInstallation = func(context.Context) error {
			migrated++
			if migrated == 1 {
				return fmt.Errorf("file changed: %w", openwrt.ErrMigrationConflict)
			}
			return nil
		}
		h.AdoptSystemConfig(t.Context())
		for i, id := range []string{"update", "installation"} {
			time.Sleep(time.Minute)
			synctest.Wait()
			report := readRecovery(t, h, c)
			if len(report.Tasks) != 1 || report.Tasks[0] != (recoveryTask{ID: id, State: "blocked"}) || migrated != i {
				t.Fatal(report, clean, migrated)
			}
			body := `{"id":"` + id + `","expected":"` + report.Revision + `"}`
			send := func() int {
				return settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders).Code
			}
			h.activity.RLock()
			busy := send()
			h.activity.RUnlock()
			if busy != 503 || send() != 202 {
				t.Fatal(id, busy, h.recoveryStatus())
			}
			synctest.Wait()
			if send() != 412 {
				t.Fatal("stale retry", id)
			}
		}
		if clean != 2 || migrated != 2 || len(readRecovery(t, h, c).Tasks) != 0 {
			t.Fatal(h.recoveryStatus(), clean, migrated)
		}
	})
}

func TestRecoveryInstallationDetails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		resume := make(chan struct{})
		calls := 0
		h.runtime.MigrateInstallation = func(ctx context.Context) error {
			calls++
			if calls == 1 {
				select {
				case <-resume:
				case <-ctx.Done():
				}
				return syscall.EIO
			}
			return nil
		}

		// 保持调度版本不变, 分别模拟同一路径的原因变化和同一原因的路径变化.
		var previous string
		for _, issue := range []openwrt.MigrationIssue{
			{Reason: "migration_script_content", Path: "/etc/init.d/capybara"},
			{Reason: "migration_script", Path: "/etc/init.d/capybara"},
			{Reason: "migration_script", Path: "/opt/capybara/init.d/capybara"},
		} {
			h.migrationIssue.Store(&issue)
			report := readRecovery(t, h, c)
			want := recoveryTask{ID: "installation", State: "blocked", MigrationIssue: issue}
			if len(report.Tasks) != 1 || report.Tasks[0] != want || report.Revision == previous {
				t.Fatal(report)
			}
			if previous != "" {
				body := `{"id":"installation","expected":"` + previous + `"}`
				if w := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders); w.Code != 412 {
					t.Fatal("stale migration", w.Code, w.Body)
				}
			}
			previous = report.Revision
		}
		body := `{"id":"installation","expected":"` + previous + `"}`
		w := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders)
		if w.Code != 202 || !strings.Contains(w.Body.String(), `"state":"running"`) ||
			strings.Contains(w.Body.String(), `"reason"`) || strings.Contains(w.Body.String(), `"path"`) {
			t.Fatal(w.Code, w.Body)
		}
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0] != (recoveryTask{ID: "installation", State: "running"}) {
			t.Fatal(tasks)
		}
		close(resume)
		synctest.Wait()
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0] != (recoveryTask{ID: "installation", State: "waiting"}) {
			t.Fatal(tasks)
		}
		time.Sleep(initialRetry)
		synctest.Wait()
		if tasks := readRecovery(t, h, c).Tasks; calls != 2 || len(tasks) != 0 {
			t.Fatal(calls, tasks)
		}
	})
}

func TestRecoveryInstallationReasonChange(t *testing.T) {
	var logs bytes.Buffer
	ctx := diagnostics.New(&logs, &logs).Context(t.Context())
	h := &api{}
	unknown := fmt.Errorf("/private/file: %w", openwrt.ErrMigrationConflict)
	filesystem := errors.Join(unknown, syscall.EXDEV)
	for _, err := range []error{unknown, filesystem, filesystem} {
		h.runtime.MigrateInstallation = func(context.Context) error { return err }
		if h.migrateInstallation(ctx, true) {
			t.Fatal("scheduled a blocked migration")
		}
	}
	if tasks := h.recoveryStatus().Tasks; len(tasks) != 1 || tasks[0].Reason != "migration_filesystem" || tasks[0].Path != "" {
		t.Fatal(tasks)
	}
	got := logs.String()
	if strings.Count(got, `"action":"service.migration"`) != 2 || !strings.Contains(got, `"reason":"conflict"`) ||
		!strings.Contains(got, `"reason":"migration_filesystem"`) || strings.Contains(got, "private") {
		t.Fatal(got)
	}
}

// 上次启动可能因升级清理中断而仍在使用旧目录. 成功重试后仅唤醒此前
// 需要重新核对的服务, 保留无关的人工冲突和正常运行的服务.
func TestRecoveryInstallationRechecksServices(t *testing.T) {
	for _, id := range []recoveryKind{recoverUpdate, recoverInstallation} {
		t.Run(recoveryNames[id], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := &api{}
				defer h.recovery.stop()
				h.runtime.FinishUpdate = func() error { return nil }
				h.runtime.MigrateInstallation = func(context.Context) error { return nil }
				h.dohBlocked.Store(true)
				h.proxyBlocked.Store(true)
				h.dnsBlocked.Store(true)
				h.davBlocked.Store(true)
				h.tasksBlocked.Store(true)
				if h.retryRecovery(t.Context(), id) {
					t.Fatal("unexpected installation retry")
				}
				tasks := h.recoveryStatus().Tasks
				if len(tasks) != 5 {
					t.Fatal(tasks)
				}
				for _, task := range tasks {
					want := "waiting"
					if task.ID == "tasks" {
						want = "blocked"
					}
					if task.State != want {
						t.Fatal(tasks)
					}
				}
			})
		})
	}
}
