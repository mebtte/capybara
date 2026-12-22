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

const runFields = "id,task_id,name,trigger,started_at,duration_ms,status,exit_code"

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
	return h.runs("SELECT "+runFields+" FROM task_runs WHERE task_id=? ORDER BY id DESC LIMIT 100", taskID)
}

// 仍在执行的记录优先, 避免被后续跳过的计划遮挡.
func (h History) LatestAll() (map[string]*Run, error) {
	rows, err := h.runs("SELECT " + runFields + ` FROM task_runs WHERE id IN (
		SELECT COALESCE(MAX(id) FILTER (WHERE status='running'), MAX(id))
		FROM task_runs GROUP BY task_id)`)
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
	rows, err := h.runs("SELECT "+runFields+` FROM task_runs WHERE task_id=?
		ORDER BY (status='running') DESC,id DESC LIMIT 1`, taskID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (h History) Output(taskID string, id int64) (string, error) {
	var output string
	err := h.transaction(false, func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT output FROM task_runs WHERE task_id=? AND id=?", taskID, id).Scan(&output)
	})
	if errors.Is(err, errNoHistory) {
		err = sql.ErrNoRows
	}
	return output, err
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
