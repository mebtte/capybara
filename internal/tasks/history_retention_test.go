package tasks

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/store"
)

// 直接核对已提交的行数, 避免 History 自身的查询触发下一轮清理.
func checkRunCount(t *testing.T, path string, want int) {
	t.Helper()
	db, err := store.OpenPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM task_runs").Scan(&count); err != nil || count != want {
		t.Fatal("stored runs", count, err)
	}
}

func TestTaskRetention(t *testing.T) {
	h := History{Dir: filepath.Join(t.TempDir(), "history")}
	task, other := sampleTask("a"), sampleTask("b")
	synctest.Test(t, func(t *testing.T) {
		// 使用升级前的表结构. 两个任务均已停用, 只通过查询触发清理.
		db, err := store.OpenPrivate(h.Path())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(historySchema); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO task_runs(task_id,name,trigger,started_at,status,output) VALUES
			(?1,'任务','manual',?3,'success','old'),
			(?2,'任务','scheduled',?3,'failed','expired'),
			(?1,'任务','manual',?3+1,'success','new')`, task.ID, other.ID, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(90 * 24 * time.Hour)
		if output, err := h.Output(task.ID, 1); err != nil || output != "old" {
			t.Fatal("at boundary", output, err)
		}
		time.Sleep(time.Second)
		if _, err := h.Output(task.ID, 1); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("expired output", err)
		}
		checkRunCount(t, h.Path(), 1)
		if rows, err := h.List(""); err != nil || len(rows) != 1 || rows[0].ID != 3 {
			t.Fatal("global history", rows, err)
		}
		if last, err := h.LatestAll(); err != nil || len(last) != 1 || last[task.ID] == nil || last[task.ID].ID != 3 {
			t.Fatal("latest runs", last, err)
		}
		if latest, err := h.Latest(other.ID); err != nil || latest != nil {
			t.Fatal("expired summary", latest, err)
		}
		time.Sleep(time.Second)
		file, err := os.CreateTemp(h.Dir, "snapshot-*")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := h.Snapshot(t.Context(), file); err != nil {
			t.Fatal(err)
		}
		checkRunCount(t, file.Name(), 0)
		if rows, err := h.List(task.ID); err != nil || len(rows) != 0 {
			t.Fatal("expired page", rows, err)
		}
	})
}

func TestTaskRetentionWhileRunning(t *testing.T) {
	h := History{Dir: filepath.Join(t.TempDir(), "history")}
	task := sampleTask("f")
	synctest.Test(t, func(t *testing.T) {
		success := func() outcome { return outcome{status: "success"} }
		if err := h.execute(sampleTask("a"), "manual", nil, success); err != nil {
			t.Fatal(err)
		}
		// 模拟路由器校时大幅向前跳跃, 持锁执行器仍能正常写回结果.
		err := h.execute(task, "manual", func(active Run) error {
			time.Sleep(91 * 24 * time.Hour)
			if err := h.Execute(task, "scheduled", nil); err != nil {
				return err
			}
			checkRunCount(t, h.Path(), 2)
			last, err := h.Latest(task.ID)
			if err != nil || last == nil || last.ID != active.ID || last.Status != "running" {
				t.Fatal("active run", last, err)
			}
			return nil
		}, success)
		if err != nil {
			t.Fatal(err)
		}
		if rows, err := h.List(task.ID); err != nil || len(rows) != 1 || rows[0].Status != "skipped" {
			t.Fatal("after completion", rows, err)
		}
	})
}
