package tasks

import (
	"database/sql"
	"errors"
	"os"
	"time"

	"capybara/internal/rebootlock"
)

// Execute 在配置锁内接收已核对版本的脚本快照. 登记成功后由 started 释放配置锁,
// 独立执行器持有任务锁直到保存结果, 期间允许其它任务执行或修改配置.
func (h History) Execute(t Task, trigger string, started func(Run) error) error {
	if t.Action != "" {
		return os.ErrInvalid
	}
	return h.execute(t, trigger, started, func() outcome {
		return runScript(t.Definition, time.Duration(t.Timeout)*time.Minute)
	})
}

// 重启和脚本共享去重和历史记录. 成功表示系统已受理重启, 实际开机时间由系统页核对.
func (h History) ExecuteReboot(t Task, trigger string, request func() error) error {
	if t.Action != ActionReboot || request == nil {
		return os.ErrInvalid
	}
	var commandErr error
	err := h.execute(t, trigger, nil, func() outcome {
		commandErr = request()
		switch {
		case commandErr == nil:
			return outcome{status: "success", output: "系统已受理重启请求"}
		case errors.Is(commandErr, rebootlock.ErrBusy):
			return outcome{status: "skipped", output: "系统忙, 已跳过本次重启"}
		default:
			return outcome{status: "failed", output: "重启请求失败"}
		}
	})
	if trigger == "scheduled" && errors.Is(commandErr, rebootlock.ErrBusy) {
		return err
	}
	return errors.Join(commandErr, err)
}

func (h History) execute(t Task, trigger string, started func(Run) error, execute func() outcome) error {
	if !ValidID(t.ID) || trigger != "manual" && trigger != "scheduled" {
		return os.ErrInvalid
	}
	if err := t.Validate(); err != nil {
		return err
	}
	run := Run{TaskID: t.ID, Name: t.Name, Trigger: trigger, StartedAt: time.Now().Unix(), Status: "running"}
	lock, err := h.claim(&run)
	if lock != nil {
		defer lock.Close()
	}
	if err != nil || run.ID == 0 || run.Status == "skipped" {
		return err
	}
	if started != nil {
		if err := started(run); err != nil {
			return errors.Join(err, h.finish(run.ID, 0, outcome{status: "interrupted"}))
		}
	}
	start := time.Now()
	result := execute()
	return h.finish(run.ID, time.Since(start).Milliseconds(), result)
}

func (h History) claim(run *Run) (*os.File, error) {
	var lock *os.File
	err := h.transaction(true, func(tx *sql.Tx) error {
		var err error
		var message string
		lock, err = rebootlock.Exclusive(h.lockPath(run.TaskID))
		switch {
		case errors.Is(err, rebootlock.ErrBusy):
			if run.Trigger == "manual" {
				return ErrBusy
			}
			run.Status, message = "skipped", "上次运行仍在进行"
		case err != nil:
			return err
		}
		// 重合计划可能由多个 crond 子进程触发. 即使第一个执行器已经退出,
		// 唯一索引仍保证同一分钟只登记一次, 手动运行另行计数.
		err = tx.QueryRow(`INSERT INTO task_runs(task_id,name,trigger,started_at,status,output)
			VALUES (?,?,?,?,?,?)
			ON CONFLICT(task_id, started_at / 60) WHERE trigger='scheduled' DO NOTHING RETURNING id`,
			run.TaskID, run.Name, run.Trigger, run.StartedAt, run.Status, message).Scan(&run.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// 连续跳过时保留正在运行的记录, 供执行器写回最终结果.
		_, err = tx.Exec(`DELETE FROM task_runs WHERE id IN (
			SELECT id FROM task_runs WHERE task_id=?
			ORDER BY (status='running') DESC,id DESC LIMIT -1 OFFSET 100)`, run.TaskID)
		return err
	})
	return lock, err
}

func (h History) finish(id, elapsed int64, result outcome) error {
	return h.transaction(false, func(tx *sql.Tx) error {
		row, err := tx.Exec(`UPDATE task_runs SET status=?,exit_code=?,duration_ms=?,output=?
			WHERE id=? AND status='running'`, result.status, result.exitCode, elapsed, result.output, id)
		if err != nil {
			return err
		}
		count, err := row.RowsAffected()
		if err == nil && count != 1 {
			return sql.ErrNoRows
		}
		return err
	})
}
