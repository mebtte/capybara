package openwrt

import (
	"context"
	"errors"
	"slices"
	"syscall"

	"capybara/internal/tasks"
)

var ErrTaskBackupSize = errors.New("定时任务备份超过 4 MiB")

// 正常读取时与执行器共享目录锁, 以免备份让定时重启判定为写入中.
// 若先前写入中断, 转入原写锁和恢复流程, 再从同一现场读取任务与待删除项.
func (m *TaskManager) readTaskBackup(ctx context.Context, read func(tasks.History, cronFile) error) error {
	h, release, err := m.acquire(ctx, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	if _, phase, err := loadTaskRecord(h.Dir); err != nil || phase != "" {
		release()
		return m.editTasks(ctx, read)
	}
	defer release()
	file, err := readCronFile(m.path)
	if err != nil {
		return err
	}
	return read(h, file)
}

func (m *TaskManager) BackupSnapshot(ctx context.Context) ([]tasks.Task, []TaskDeletion, error) {
	list := []tasks.Task{}
	var deleted []TaskDeletion
	err := m.readTaskBackup(ctx, func(h tasks.History, file cronFile) error {
		var err error
		deleted, err = readTaskDeletions(h.Dir)
		if err != nil {
			return err
		}
		// 在保留下一个脚本之前限制总量, 避免大任务表耗尽路由器内存.
		left := 4 << 20
		return walkTaskEntries(h.Dir, file.body, "", func(e taskEntry) error {
			left -= len(e.ID) + len(e.Name) + len(e.Code)
			for _, p := range e.Plans {
				left -= len(p.Kind) + len(p.Cron)
			}
			if left < 0 {
				return ErrTaskBackupSize
			}
			list = append(list, e.Task)
			return ctx.Err()
		})
	})
	if err != nil {
		return nil, nil, err
	}
	return list, deleted, nil
}

// 空的预期版本要求锁内核对该 ID 仍然空缺. 本机按停用的计划生成自己的脚本版本.
func (m *TaskManager) RestoreTask(ctx context.Context, task tasks.Task, timezone string) error {
	if !tasks.ValidID(task.ID) {
		return ErrTaskInvalid
	}
	task.Plans = slices.Clone(task.Plans)
	for i := range task.Plans {
		task.Plans[i].Enabled = false
	}
	return m.applyTaskChange(ctx, TaskChange{ID: task.ID, Definition: &task.Definition, Timezone: timezone, restoring: true})
}
