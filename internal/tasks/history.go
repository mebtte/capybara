package tasks

import (
	"database/sql"
	"errors"
	"os"
)

// Run 只携带列表所需的元数据, 按需读取单次运行的输出.
type Run struct {
	ID         int64  `json:"id"`
	TaskID     string `json:"taskId"`
	Name       string `json:"name"`
	Trigger    string `json:"trigger"`
	StartedAt  int64  `json:"startedAt"`
	DurationMs *int64 `json:"durationMs"`
	Status     string `json:"status"`
	ExitCode   *int   `json:"exitCode"`
}

const (
	MaxHistoryLimit = 100
	runFields       = "id,task_id,name,trigger,started_at,duration_ms,status,exit_code"
)

func (h History) runs(query string, args ...any) ([]Run, error) {
	runs := []Run{}
	err := h.transaction(false, func(tx *sql.Tx) error {
		rows, err := tx.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r Run
			if err := rows.Scan(&r.ID, &r.TaskID, &r.Name, &r.Trigger, &r.StartedAt, &r.DurationMs,
				&r.Status, &r.ExitCode); err != nil {
				return err
			}
			runs = append(runs, r)
		}
		return rows.Err()
	})
	if errors.Is(err, errNoHistory) {
		return runs, nil
	}
	return runs, err
}

func (h History) List(taskID string) ([]Run, error) {
	if taskID == "" {
		return h.runs("SELECT " + runFields + " FROM task_runs ORDER BY id DESC LIMIT 30")
	}
	return h.ListBefore(taskID, 0, MaxHistoryLimit)
}

// ListBefore 以最后一条记录的 ID 翻页, 避免并发新增记录导致重复. 0 表示从最新记录开始.
func (h History) ListBefore(taskID string, before int64, limit int) ([]Run, error) {
	if !ValidID(taskID) || before < 0 || limit < 1 || limit > MaxHistoryLimit {
		return nil, os.ErrInvalid
	}
	const query = "SELECT " + runFields + " FROM task_runs WHERE task_id=?"
	if before == 0 {
		return h.runs(query+" ORDER BY id DESC LIMIT ?", taskID, limit)
	}
	return h.runs(query+" AND id < ? ORDER BY id DESC LIMIT ?", taskID, before, limit)
}

// 先查运行中的记录, 再取最大 ID. 两次查找分别使用 active_task 和 runs_by_task 索引.
const latestRuns = `SELECT ` + runFields + ` FROM task_runs WHERE id IN (
	SELECT COALESCE(
		(SELECT id FROM task_runs WHERE task_id=tasks.key AND status='running'),
		(SELECT MAX(id) FROM task_runs WHERE task_id=tasks.key)
	) FROM tasks)`

func (h History) LatestAll() (map[string]*Run, error) {
	// 按索引直接定位下一个任务 ID, 让轮询成本随任务数增长.
	rows, err := h.runs(`WITH RECURSIVE tasks(key) AS (
		SELECT MIN(task_id) FROM task_runs
		UNION ALL
		SELECT (SELECT MIN(task_id) FROM task_runs WHERE task_id > tasks.key)
		FROM tasks WHERE key IS NOT NULL
	) ` + latestRuns)
	if err != nil {
		return nil, err
	}
	last := make(map[string]*Run, len(rows))
	for i := range rows {
		last[rows[i].TaskID] = &rows[i]
	}
	return last, nil
}

func (h History) Latest(taskID string) (*Run, error) {
	rows, err := h.runs("WITH tasks(key) AS (VALUES(?)) "+latestRuns, taskID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (h History) Output(taskID string, id int64) (string, error) {
	var output sql.NullString
	err := h.transaction(false, func(tx *sql.Tx) error {
		// 用 NULL 表示记录已失效, 让清理事务在本次查询中提交.
		return tx.QueryRow("SELECT (SELECT output FROM task_runs WHERE task_id=? AND id=?)", taskID, id).Scan(&output)
	})
	if errors.Is(err, errNoHistory) || err == nil && !output.Valid {
		err = sql.ErrNoRows
	}
	return output.String, err
}

// 调用方持有配置锁. 删除前再次核对执行器, 允许清理中断后按原 ID 重试.
func (h History) Delete(taskID string) error {
	err := h.transaction(false, func(tx *sql.Tx) error {
		busy, err := h.Busy(taskID)
		if err != nil {
			return err
		}
		if busy {
			return ErrBusy
		}
		if _, err := tx.Exec("DELETE FROM task_runs WHERE task_id=?", taskID); err != nil {
			return err
		}
		if err := os.Remove(h.lockPath(taskID)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	})
	if errors.Is(err, errNoHistory) {
		return nil
	}
	return err
}
