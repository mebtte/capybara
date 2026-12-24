package tasks

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTaskOverlap(t *testing.T) {
	task, other := sampleTask("a"), sampleTask("b")
	if dir := os.Getenv("CAPYBARA_TEST_OVERLAP"); dir != "" {
		// 模拟在独立运行进程中触发相同任务和其它定时任务.
		h := History{Dir: dir}
		if err := h.Execute(task, "manual", nil); !errors.Is(err, ErrBusy) {
			t.Fatal("manual must be blocked", err)
		}
		if err := h.Delete(task.ID); !errors.Is(err, ErrBusy) {
			t.Fatal("delete running task", err)
		}
		if err := h.Execute(task, "scheduled", nil); err != nil {
			t.Fatal(err)
		}
		if err := h.Execute(other, "manual", nil); err != nil {
			t.Fatal("unrelated task", err)
		}
		return
	}

	h := History{Dir: filepath.Join(t.TempDir(), "history")}
	if err := h.Execute(task, "manual", func(active Run) error {
		child := exec.Command(os.Args[0], "-test.run=^TestTaskOverlap$")
		child.Env = append(os.Environ(), "CAPYBARA_TEST_OVERLAP="+h.Dir)
		if output, err := child.CombinedOutput(); err != nil {
			t.Fatal("child", string(output), err)
		}
		last, err := h.LatestAll()
		if err != nil || len(last) != 2 || last[task.ID].ID != active.ID || last[task.ID].Status != "running" || last[other.ID].Status != "success" {
			t.Fatal("latest", last, err)
		}
		rows, err := h.List(task.ID)
		if err != nil || len(rows) != 2 || rows[0].Status != "skipped" || rows[1].Status != "running" {
			t.Fatal("history", rows, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if busy, err := h.Busy(task.ID); err != nil || busy {
		t.Fatal("task lock", busy, err)
	}
}

func TestTaskScheduledMinute(t *testing.T) {
	h := History{Dir: filepath.Join(t.TempDir(), "history")}
	task := sampleTask("d")
	base := time.Now().Truncate(time.Minute).Add(-4 * time.Minute).Unix()
	// 固定时间跨过一分钟边界, 覆盖首次执行尚在运行及已经完成两种重合.
	claim := func(at int64) Run {
		t.Helper()
		run := Run{TaskID: task.ID, Trigger: "scheduled", StartedAt: base + at, Name: task.Name, Status: "running"}
		lock, err := h.claim(&run)
		if lock != nil {
			defer lock.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		if run.ID > 0 && run.Status == "running" {
			if err := h.finish(run.ID, 1, outcome{status: "success"}); err != nil {
				t.Fatal(err)
			}
		}
		return run
	}
	if claim(60).ID == 0 || claim(119).ID > 0 || claim(120).ID == 0 {
		t.Fatal("minute boundary")
	}
	if err := h.Execute(task, "manual", func(Run) error {
		if run := claim(180); run.ID == 0 || run.Status != "skipped" {
			t.Fatal("first skipped trigger", run)
		}
		if run := claim(181); run.ID != 0 {
			t.Fatal("duplicate skipped trigger", run)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if rows, err := h.List(""); err != nil || len(rows) != 4 {
		t.Fatal("unexpected number of triggers", rows, err)
	}
}

func TestTaskHistoryPages(t *testing.T) {
	h := History{Dir: filepath.Join(t.TempDir(), "history")}
	task := sampleTask("f")
	if err := h.Execute(task, "manual", func(active Run) error {
		// 模拟长任务期间持续产生的跳过记录, 超过一页时仍能查到正在执行的任务.
		if err := h.transaction(false, func(tx *sql.Tx) error {
			start := active.StartedAt - 102*60
			if _, err := tx.Exec("UPDATE task_runs SET started_at=? WHERE id=?", start, active.ID); err != nil {
				return err
			}
			_, err := tx.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<101)
				INSERT INTO task_runs(task_id,name,trigger,started_at,status,output)
				SELECT ?,?,'scheduled',?+n*60,'skipped','' FROM seq`, task.ID, task.Name, start)
			return err
		}); err != nil {
			return err
		}
		if err := h.Execute(task, "scheduled", nil); err != nil {
			return err
		}
		latest, err := h.Latest(task.ID)
		if err != nil || latest == nil || latest.ID != active.ID {
			t.Fatal("active record pruned", latest, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if all, err := h.List(""); err != nil || len(all) != 30 {
		t.Fatal("global history count", len(all), err)
	}
	rows, err := h.List(task.ID)
	if err != nil || len(rows) != 100 || rows[0].ID != 103 || rows[99].ID != 4 {
		t.Fatal("first page", len(rows), err)
	}
	// 翻页期间插入本任务和同名任务的运行记录.
	if err := h.Execute(task, "manual", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.Execute(sampleTask("a"), "manual", nil); err != nil {
		t.Fatal(err)
	}
	if head, err := h.ListBefore(task.ID, 0, 1); err != nil || len(head) != 1 || head[0].ID != 104 {
		t.Fatal("task filter", head, err)
	}
	next, err := h.ListBefore(task.ID, rows[99].ID, 100)
	if err != nil || len(next) != 3 || next[0].ID != 3 || next[2].ID != 1 || next[2].Status != "success" {
		t.Fatal("next page", next, err)
	}
	if output, err := h.Output(task.ID, next[2].ID); err != nil || output != "ok!" {
		t.Fatal("oldest output", output, err)
	}
	for _, p := range []struct {
		before int64
		limit  int
	}{{-1, 5}, {10, 0}, {0, 101}} {
		if _, err := h.ListBefore(task.ID, p.before, p.limit); !errors.Is(err, os.ErrInvalid) {
			t.Fatal("invalid page", p, err)
		}
	}
}
