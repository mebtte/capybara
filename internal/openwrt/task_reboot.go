package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/rebootlock"
	"capybara/internal/tasks"
)

// 在登记历史之前立即取得系统独占锁. 即使等待历史库写入期间系统恢复空闲,
// 已判定繁忙的本次触发也只记录跳过.
func (m *TaskManager) scheduledReboot(ctx context.Context, h tasks.History, task tasks.Task, writing bool) error {
	// 同一分钟的多个 cron 子进程先按任务版本选出一个派发者, 避免后到的
	// 进程将同伴持有的系统锁误判为繁忙, 抢先写下本分钟的跳过记录.
	definition, err := openConfigFile(scriptPath(h.Dir, task.ID, task.Revision), true)
	if err != nil {
		return err
	}
	defer definition.Close()
	if err = syscall.Flock(int(definition.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	} else if err != nil {
		return err
	}
	var lock *os.File
	guard := rebootlock.ErrBusy
	if !writing {
		lock, guard = rebootlock.Reboot(filepath.Join(m.root, rebootlock.Path))
		if guard == nil {
			defer lock.Close()
		}
	}
	return h.ExecuteReboot(task, "scheduled", func() error {
		if guard != nil {
			return guard
		}
		return rebootlock.RequestLocked(lock, func() error { return m.client.Reboot(ctx) })
	})
}

// RebootTask 在确认窗口对应的版本上登记并执行重启. 调用者持有系统重启保护锁.
func (m *TaskManager) RebootTask(ctx context.Context, id, revision string, request func() error) error {
	if !tasks.ValidID(id) || !tasks.ValidRevision(revision) {
		return ErrTaskInvalid
	}
	if err := m.Recover(ctx); err != nil {
		return errors.Join(ErrTaskPending, err)
	}
	h, release, err := m.acquire(ctx, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer release()
	e, err := m.readEntry(h.Dir, id)
	if err != nil {
		return err
	}
	if e.Revision != revision || e.Action != tasks.ActionReboot {
		return ErrTaskChanged
	}
	if !m.actionAvailable(e.Action) {
		return ErrCronMissing
	}
	return h.ExecuteReboot(e.Task, "manual", request)
}
