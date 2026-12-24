package tasks

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"capybara/internal/rebootlock"
	"capybara/internal/store"
)

type History struct{ Dir string }

const historyRetention = 90 * 24 * time.Hour

var (
	ErrBusy      = errors.New("任务仍在运行")
	errNoHistory = errors.New("任务历史库尚未初始化")
	// SQLite 的文件锁按进程生效. 同一进程串行打开和关闭历史库, 脚本执行期间释放连接.
	historyMu sync.Mutex
)

const historySchema = `
CREATE TABLE task_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id TEXT NOT NULL,
  name TEXT NOT NULL,
  trigger TEXT NOT NULL CHECK(trigger IN ('manual','scheduled')),
  started_at INTEGER NOT NULL,
  duration_ms INTEGER,
  status TEXT NOT NULL CHECK(status IN ('running','success','failed','timeout','skipped','interrupted')),
  exit_code INTEGER,
  output TEXT NOT NULL CHECK(length(CAST(output AS BLOB)) <= 32768)
) STRICT;
CREATE INDEX runs_by_task ON task_runs(task_id, id DESC);
CREATE UNIQUE INDEX active_task ON task_runs(task_id) WHERE status='running';
CREATE UNIQUE INDEX scheduled_minute ON task_runs(task_id, started_at / 60) WHERE trigger='scheduled';
PRAGMA user_version=1;`

func (h History) Path() string { return filepath.Join(h.Dir, "task-runs.db") }

func (h History) lockPath(id string) string { return filepath.Join(h.Dir, "task-"+id+".lock") }

func (h History) Busy(id string) (bool, error) {
	if !ValidID(id) {
		return false, os.ErrInvalid
	}
	if _, err := os.Lstat(h.lockPath(id)); os.IsNotExist(err) {
		return false, nil
	}
	lock, err := rebootlock.Exclusive(h.lockPath(id))
	if errors.Is(err, rebootlock.ErrBusy) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, lock.Close()
}

// 同一台路由器上的独立执行器使用自己的锁. 重启或异常退出后, 下一次读写历史时
// 将失去执行器的记录标记为已中断, 保留其它仍在运行的任务.
func (h History) recoverRuns(tx *sql.Tx) error {
	rows, err := tx.Query("SELECT task_id FROM task_runs WHERE status='running'")
	if err != nil {
		return err
	}
	defer rows.Close()
	var interrupted []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		busy, err := h.Busy(id)
		if err != nil {
			return err
		}
		if !busy {
			interrupted = append(interrupted, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range interrupted {
		if _, err := tx.Exec("UPDATE task_runs SET status='interrupted' WHERE task_id=? AND status='running'", id); err != nil {
			return err
		}
	}
	return nil
}

func initHistory(tx *sql.Tx) error {
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		var populated bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*')").Scan(&populated); err != nil {
			return err
		}
		if populated {
			return os.ErrInvalid
		}
		if _, err := tx.Exec(historySchema); err != nil {
			return err
		}
		fallthrough
	case 1:
		// 旧库首次读写时补齐索引. 保留版本 1, 供升级前启动的执行器写回结果.
		_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS runs_expiry ON task_runs(started_at) WHERE status <> 'running'`)
		return err
	default:
		return os.ErrInvalid
	}
}

func (h History) transaction(create bool, fn func(*sql.Tx) error) error {
	historyMu.Lock()
	defer historyMu.Unlock()
	if !create {
		if _, err := os.Lstat(h.Path()); os.IsNotExist(err) {
			return errNoHistory
		}
	}
	db, err := store.OpenPrivate(h.Path())
	if err != nil {
		return err
	}
	defer db.Close()
	return h.runTransaction(db, fn)
}

func (h History) runTransaction(db *sql.DB, fn func(*sql.Tx) error) error {
	// BEGIN IMMEDIATE 使执行器登记, 中断恢复和清理跨进程串行提交.
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := initHistory(tx); err != nil {
		return err
	}
	if err := h.recoverRuns(tx); err != nil {
		return err
	}
	// 读写均按开始时间清理所有任务, 包括已经停用的计划. 持锁记录保留到执行器写回.
	before := time.Now().Add(-historyRetention).Unix()
	if _, err := tx.Exec(`DELETE FROM task_runs WHERE started_at < ? AND status <> 'running'`, before); err != nil {
		return err
	}
	if fn != nil {
		if err := fn(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (h History) Snapshot(ctx context.Context, file *os.File) error {
	historyMu.Lock()
	defer historyMu.Unlock()
	if _, err := os.Lstat(h.Path()); err != nil {
		return err
	}
	db, err := store.OpenPrivate(h.Path())
	if err != nil {
		return err
	}
	defer db.Close()
	if err := h.runTransaction(db, nil); err != nil {
		return err
	}
	return store.SnapshotDB(ctx, db, file)
}
