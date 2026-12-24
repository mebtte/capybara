package openwrt

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"

	"capybara/internal/rebootlock"
	"capybara/internal/tasks"
)

func TestTaskScheduledReboot(t *testing.T) {
	for _, scenario := range []string{"accepted", "failed", "busy", "pending"} {
		t.Run(scenario, func(t *testing.T) {
			f := newTaskFixture(t)
			guard := filepath.Join(f.root, rebootlock.Path)
			if err := os.MkdirAll(filepath.Dir(guard), 0700); err != nil {
				t.Fatal(err)
			}
			task := f.save(t, tasks.Task{}, tasks.Definition{Name: "周日重启", Action: tasks.ActionReboot, Plans: []tasks.Plan{
				{Kind: "week", Cron: "0 3 * * 0", Enabled: true}, {Kind: "daily", Cron: "0 3 * * *", Enabled: true},
			}})
			// 独立进程只读取磁盘, 真实 ubus 由命令替身隔离.
			calls := 0
			f.client.run = func(cmd *exec.Cmd) error {
				if !slices.Equal(cmd.Args, []string{"/bin/ubus", "call", "system", "reboot"}) {
					t.Fatal(cmd.Args)
				}
				calls++
				if _, err := rebootlock.Activity(guard); !errors.Is(err, rebootlock.ErrBusy) {
					t.Fatal("unprotected reboot", err)
				}
				if scenario == "failed" {
					return errUnavailable
				}
				return nil
			}
			wantStatus, wantCalls := "success", 1
			switch scenario {
			case "busy":
				lock, err := rebootlock.Activity(guard)
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
				wantStatus, wantCalls = "skipped", 0
			case "pending":
				if err := rebootlock.Request(guard, func() error { return nil }); err != nil {
					t.Fatal(err)
				}
				wantStatus, wantCalls = "skipped", 0
			case "failed":
				wantStatus = "failed"
			}
			if err := f.Dispatch("manual", task.ID, task.Revision, io.Discard); !errors.Is(err, ErrTaskInvalid) {
				t.Fatal("script dispatcher accepted manual reboot", err)
			}
			err := f.Dispatch("scheduled", task.ID, task.Revision, io.Discard)
			if scenario == "failed" && !errors.Is(err, errUnavailable) || scenario != "failed" && err != nil {
				t.Fatal(err)
			}
			if calls != wantCalls {
				t.Fatal(calls)
			}
			h := tasks.History{Dir: f.dir}
			runs, err := h.List(task.ID)
			if err != nil || len(runs) != 1 || runs[0].Trigger != "scheduled" || runs[0].Status != wantStatus {
				t.Fatal(runs, err)
			}
			if out, err := h.Output(task.ID, runs[0].ID); err != nil || !strings.Contains(out, "重启") {
				t.Fatal(out, err)
			}
			if scenario == "failed" {
				lock, err := rebootlock.Activity(guard)
				if err != nil {
					t.Fatal("failed reboot retained marker", err)
				}
				lock.Close()
			}
			if scenario == "accepted" {
				if _, err := rebootlock.Activity(guard); !errors.Is(err, rebootlock.ErrPending) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestTaskManualRebootVersion(t *testing.T) {
	f := newTaskFixture(t)
	script := f.save(t, tasks.Task{}, testDefinition())
	original := f.save(t, tasks.Task{}, tasks.Definition{Name: "重启路由器", Action: tasks.ActionReboot, Plans: []tasks.Plan{}})
	d := original.Definition
	d.Name = "周末重启"
	updated := f.save(t, original, d)
	calls := 0
	request := func() error { calls++; return nil }
	for _, task := range []tasks.Task{script, original} {
		if err := f.RebootTask(t.Context(), task.ID, task.Revision, request); !errors.Is(err, ErrTaskChanged) {
			t.Fatal(err)
		}
	}
	if err := f.Dispatch("scheduled", updated.ID, updated.Revision, io.Discard); !errors.Is(err, ErrTaskChanged) {
		t.Fatal(err)
	}
	if err := f.RebootTask(t.Context(), updated.ID, updated.Revision, request); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	runs, err := (tasks.History{Dir: f.dir}).List(updated.ID)
	if err != nil || len(runs) != 1 || runs[0].Status != "success" || runs[0].Trigger != "manual" {
		t.Fatal(runs, err)
	}
}

// 触发时遇到编辑写锁, 即使稍后拿到的任务版本相同也只登记跳过.
func TestTaskRebootWhileEditing(t *testing.T) {
	f := newTaskFixture(t)
	task := f.save(t, tasks.Task{}, tasks.Definition{Name: "重启", Action: tasks.ActionReboot,
		Plans: []tasks.Plan{{Kind: "daily", Cron: "0 4 * * *", Enabled: true}}})
	synctest.Test(t, func(t *testing.T) {
		h, release, err := f.acquire(t.Context(), syscall.LOCK_EX)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- f.Dispatch("scheduled", task.ID, task.Revision, io.Discard) }()
		synctest.Wait()
		release()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		run, err := h.Latest(task.ID)
		if err != nil || run == nil || run.Status != "skipped" {
			t.Fatal(run, err)
		}
	})
}

// 先到的执行器已取得任务和系统锁, 正准备登记运行记录. 后到的执行器
// 应把本分钟留给前者, 且两者结束后再次派发仍由历史库去重.
func TestTaskRebootOverlappingSchedules(t *testing.T) {
	f := newTaskFixture(t)
	guard := filepath.Join(f.root, rebootlock.Path)
	if err := os.MkdirAll(filepath.Dir(guard), 0700); err != nil {
		t.Fatal(err)
	}
	task := f.save(t, tasks.Task{}, tasks.Definition{Name: "重启", Action: tasks.ActionReboot, Plans: []tasks.Plan{
		{Kind: "daily", Cron: "0 4 * * *", Enabled: true}, {Kind: "week", Cron: "0 4 * * 1", Enabled: true},
	}})
	first, err := openConfigFile(scriptPath(f.dir, task.ID, task.Revision), true)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := syscall.Flock(int(first.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	lock, err := rebootlock.Reboot(guard)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	dispatch := func() {
		t.Helper()
		if err := f.Dispatch("scheduled", task.ID, task.Revision, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	dispatch()
	h := tasks.History{Dir: f.dir}
	if rows, err := h.List(task.ID); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	first.Close()
	lock.Close()
	calls := 0
	f.client.run = func(*exec.Cmd) error { calls++; return nil }
	synctest.Test(t, func(t *testing.T) {
		dispatch()
		dispatch()
		if rows, err := h.List(task.ID); err != nil || len(rows) != 1 || rows[0].Status != "success" || calls != 1 {
			t.Fatal(rows, err, calls)
		}
	})
}
