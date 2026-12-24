package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"capybara/internal/store"
	"capybara/internal/tasks"
)

func TestTaskMigrateReboot(t *testing.T) {
	for _, tc := range []struct {
		name    string
		old     store.RebootPlan
		want    tasks.Plan
		running bool
	}{
		{"week", store.RebootPlan{Enabled: true, Time: "23:09", Days: []int{7, 3}}, tasks.Plan{Kind: "week", Enabled: true, Cron: "9 23 * * 3,0"}, true},
		{"stopped", store.RebootPlan{Enabled: true, Time: "00:00", Days: []int{7}}, tasks.Plan{Kind: "week", Enabled: true, Cron: "0 0 * * 0"}, false},
		{"paused", store.DefaultRebootPlan(), tasks.Plan{Kind: "daily", Cron: "0 4 * * *"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTaskFixture(t)
			ctx := t.Context()
			// 备份使用固件的正式目录结构, 保留管理员在受管段两侧的配置.
			f.path = filepath.Join(f.root, RootCrontabPath)
			if err := os.MkdirAll(filepath.Dir(f.path), 0700); err != nil {
				t.Fatal(err)
			}
			const suffix = "# administrator"
			if err := os.WriteFile(f.path, []byte(unrelatedCron+cronBlock(tc.old)+suffix), 0600); err != nil {
				t.Fatal(err)
			}
			f.service.running, f.service.enabled = tc.running, tc.running
			results := make(chan error, 2)
			for range 2 {
				go func() { results <- f.MigrateReboot(ctx) }()
			}
			for range 2 {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			index, err := f.Index(ctx, "")
			if err != nil || len(index.Tasks) != 1 {
				t.Fatal(index, err)
			}
			got := index.Tasks[0]
			if got.Action != tasks.ActionReboot || got.Name != "重启路由器" || !slices.Equal(got.Plans, []tasks.Plan{tc.want}) || got.MissingAction {
				t.Fatal(got)
			}
			if (len(got.Next) > 0) != tc.want.Enabled || (index.CronIssue == "stopped") != (tc.want.Enabled && !tc.running) {
				t.Fatal(index)
			}
			var changes []string
			if tc.running && tc.old.Enabled {
				changes = []string{"reload"}
			}
			if !slices.Equal(f.service.changes, changes) || f.service.running != tc.running || f.service.enabled != tc.running {
				t.Fatal(f.service.changes)
			}
			file, err := readCronFile(f.path)
			if err != nil || file.body != unrelatedCron+taskBlock(got.Task)+suffix {
				t.Fatal(file, err)
			}
			path := scriptPath(f.dir, got.ID, got.Revision)
			data, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(data), `"action":"reboot"`) || strings.Count(string(data), "\n") != 1 || data[len(data)-1] != '\n' {
				t.Fatal(string(data), err)
			}
			files, err := TaskBackupFiles(f.root)
			if err != nil || !slices.Equal(files, []string{filepath.Base(path)}) {
				t.Fatal(files, err)
			}
			// 迁移后的修复和删除使用普通任务的版本及服务逻辑.
			if tc.old.Enabled {
				r := taskRef(got.Task)
				r.Repair = true
				if _, err = f.Change(ctx, r); err != nil || !f.service.enabled || !f.service.running {
					t.Fatal(err)
				}
			}
			if _, err = f.Change(ctx, taskRef(got.Task)); err != nil {
				t.Fatal(err)
			}
			if err = f.MigrateReboot(ctx); err != nil {
				t.Fatal(err)
			}
			if file, err = readCronFile(f.path); err != nil || file.body != unrelatedCron+suffix {
				t.Fatal(file, err)
			}
		})
	}
}

func TestTaskMigrateRebootConflictAndRollback(t *testing.T) {
	f := newTaskFixture(t)
	ctx := t.Context()
	before := f.save(t, tasks.Task{}, testDefinition())
	file, _ := readCronFile(f.path)
	plan := store.DefaultRebootPlan()
	plan.Enabled = true
	legacy := cronBlock(plan)
	f.service.running = true
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(f.path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkFailure := func(body string, want error) {
		t.Helper()
		write(body)
		if err := f.MigrateReboot(ctx); !errors.Is(err, want) {
			t.Fatal(err)
		}
		if after, err := readCronFile(f.path); err != nil || after.body != body {
			t.Fatal(after, err)
		}
	}
	checkFailure(file.body+legacy+legacy, ErrCronConflict)
	checkFailure(file.body+strings.Replace(legacy, scheduledCommand, "/sbin/reboot", 1), ErrCronConflict)
	checkFailure(file.body+strings.Replace(legacy, scheduledCommand, scheduledCommand+"; echo custom", 1), ErrCronConflict)
	if len(f.service.changes) != 0 {
		t.Fatal(f.service.changes)
	}

	f.service.fail = func(action string) bool { f.service.fail = nil; return action == "reload" }
	checkFailure(file.body+legacy, ErrCronStopped)
	if err := f.MigrateReboot(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := readCronFile(f.path)
	if err != nil || !strings.HasPrefix(after.body, file.body) {
		t.Fatal(after, err)
	}
	checkFailure(after.body+legacy, ErrCronConflict)
	if e, err := f.readEntry(f.dir, before.ID); err != nil || e.Revision != before.Revision {
		t.Fatal(e, err)
	}
}

func TestTaskMigrateRebootInterrupted(t *testing.T) {
	for _, phase := range []string{"definition", "published", "stopped"} {
		t.Run(phase, func(t *testing.T) {
			f := newTaskFixture(t)
			ctx := t.Context()
			p := store.DefaultRebootPlan()
			p.Enabled = true
			original := unrelatedCron + cronBlock(p)
			next := tasks.Task{ID: rebootMigrationID, Definition: tasks.Definition{
				Name: "重启路由器", Action: tasks.ActionReboot, Plans: []tasks.Plan{{Kind: "daily", Enabled: true, Cron: "0 4 * * *"}},
			}}
			body, rev := taskScript(next.Definition)
			next.Revision = rev
			f.service.running = phase != "stopped"
			r := taskRecord{ID: next.ID, After: rev, Original: Revision(original), Reload: true, Running: f.service.running}
			if err := r.save(f.dir); err != nil {
				t.Fatal(err)
			}
			if err := installManagedFile(scriptPath(f.dir, next.ID, rev), body); err != nil {
				t.Fatal(err)
			}
			written := unrelatedCron + taskBlock(next)
			if phase == "definition" {
				written = original
			}
			if err := os.WriteFile(f.path, []byte(written), 0600); err != nil {
				t.Fatal(err)
			}
			// 启动时旧段已被原子替换的任务进入通用恢复, 尚有旧段的任务先恢复再迁移.
			if phase == "published" {
				f.service.fail = func(action string) bool { return action == "reload" }
				for range 2 {
					if err := f.Recover(ctx); !errors.Is(err, ErrCronStopped) {
						t.Fatal(err)
					}
				}
				f.service.fail = nil
			}
			for range 2 {
				if err := f.MigrateReboot(ctx); err != nil {
					t.Fatal(err)
				}
				if err := f.Recover(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if after, err := readCronFile(f.path); err != nil || after.body != unrelatedCron+taskBlock(next) {
				t.Fatal(after, err)
			}
			if f.service.enabled || f.service.running != r.Running {
				t.Fatal(f.service.changes)
			}
			if _, pending, err := loadTaskRecord(f.dir); err != nil || pending != "" {
				t.Fatal(pending, err)
			}
		})
	}
}
