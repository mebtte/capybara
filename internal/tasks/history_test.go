package tasks

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sampleTask(id string) Task {
	return Task{ID: strings.Repeat(id, 32), Revision: strings.Repeat("a", 64),
		Definition: Definition{Name: "检查磁盘", Code: "printf 'ok'; printf '!' >&2", Interpreter: "sh", Timeout: 1}}
}

func TestTaskHistory(t *testing.T) {
	h := History{Dir: filepath.Join(t.TempDir(), "private")}
	task, other := sampleTask("a"), sampleTask("b")
	if list, err := h.List(""); err != nil || list == nil || len(list) != 0 {
		t.Fatal("empty history", list, err)
	}
	if _, err := os.Stat(h.Path()); !os.IsNotExist(err) {
		t.Fatal("empty history created a database", err)
	}
	if err := h.Execute(task, "manual", func(run Run) error {
		if run.TaskID != task.ID || run.Status != "running" || run.StartedAt == 0 || run.ID == 0 {
			t.Fatalf("initial state: %+v", run)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(h.Path()); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	run, err := h.Latest(task.ID)
	if err != nil || run == nil || run.Status != "success" || run.DurationMs == nil || run.ExitCode == nil || *run.ExitCode != 0 {
		t.Fatal(run, err)
	}
	if output, err := h.Output(task.ID, run.ID); err != nil || output != "ok!" {
		t.Fatal("combined output", output, err)
	}
	if _, err := h.Output(other.ID, run.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("other task read output", err)
	}
	if err := h.Execute(other, "scheduled", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.Delete(task.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.Delete(task.ID); err != nil {
		t.Fatal("retry deletion", err)
	}
	if _, err := os.Lstat(h.lockPath(task.ID)); !os.IsNotExist(err) {
		t.Fatal("execution lock left", err)
	}
	if _, err := h.Output(task.ID, run.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("deleted task output", err)
	}
	if rows, err := h.List(""); err != nil || len(rows) != 1 || rows[0].TaskID != other.ID {
		t.Fatal("other task", rows, err)
	}
}

func TestTaskSnapshot(t *testing.T) {
	h := History{Dir: filepath.Join(t.TempDir(), "data")}
	task := sampleTask("c")
	restored := History{Dir: filepath.Join(t.TempDir(), "restored")}
	if err := os.Mkdir(restored.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := h.Execute(task, "manual", func(Run) error {
		file, err := os.OpenFile(restored.Path(), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer file.Close()
		return h.Snapshot(t.Context(), file)
	}); err != nil {
		t.Fatal(err)
	}
	// 固件升级恢复时执行器已随之前的开机周期结束.
	if last, err := restored.Latest(task.ID); err != nil || last == nil || last.Status != "interrupted" {
		t.Fatal("restored running row", last, err)
	}
	if last, err := h.Latest(task.ID); err != nil || last == nil || last.Status != "success" {
		t.Fatal("source row", last, err)
	}
}

func TestTaskAborted(t *testing.T) {
	task := sampleTask("e")
	if dir := os.Getenv("CAPYBARA_TEST_RUN_HISTORY"); dir != "" {
		h := History{Dir: dir}
		err := h.Execute(task, "manual", func(Run) error { os.Exit(0); return nil })
		t.Fatal("failed to simulate interrupted runner", err)
	}
	h := History{Dir: filepath.Join(t.TempDir(), "history")}
	child := exec.Command(os.Args[0], "-test.run=^TestTaskAborted$")
	child.Env = append(os.Environ(), "CAPYBARA_TEST_RUN_HISTORY="+h.Dir)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatal("child", string(output), err)
	}
	for range 2 {
		last, err := h.Latest(task.ID)
		if err != nil || last == nil || last.Status != "interrupted" || last.ExitCode != nil {
			t.Fatal(last, err)
		}
	}
	if err := h.Execute(task, "manual", nil); err != nil {
		t.Fatal("rerun", err)
	}
	callbackErr := errors.New("handoff failed")
	if err := h.Execute(task, "manual", func(Run) error { return callbackErr }); !errors.Is(err, callbackErr) {
		t.Fatal("handoff", err)
	}
	if last, err := h.Latest(task.ID); err != nil || last == nil || last.Status != "interrupted" {
		t.Fatal("handoff failure state", last, err)
	}
}
