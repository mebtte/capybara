package rulesync

import (
	"context"
	"errors"

	"capybara/internal/openwrt"
	"capybara/internal/tasks"
	"capybara/internal/webdav"
)

type RemoteTask struct {
	backupTask
	Revision string `json:"revision"`
	Local    bool   `json:"local"`
}

// 查看和恢复均可独立于自动备份开关使用, 共用上传锁以固定 WebDAV 目录.
func (m *Manager) withRemoteTasks(ctx context.Context, visit func(string, []backupTask) error) error {
	if m.tasks == nil {
		return ErrStorage
	}
	j := m.Job(webdav.Tasks)
	release, err := j.lock()
	if err != nil {
		return err
	}
	defer release()
	c, err := m.load()
	if err != nil {
		return err
	}
	if c.Config.Address == "" {
		return errUnconfigured
	}
	rows, _, err := j.readTasks(ctx, c, false)
	if err != nil {
		return err
	}
	return visit(c.Endpoint, rows)
}

func (m *Manager) RemoteTasks(ctx context.Context) ([]RemoteTask, error) {
	result := []RemoteTask{}
	err := m.withRemoteTasks(ctx, func(endpoint string, rows []backupTask) error {
		local, _, err := m.tasks.BackupSnapshot(ctx)
		if err != nil {
			return taskStorageError(err)
		}
		ids := make(map[string]bool, len(local))
		for _, t := range local {
			ids[t.ID] = true
		}
		for _, row := range rows {
			result = append(result, RemoteTask{row, taskReviewVersion(endpoint, row), ids[row.ID]})
		}
		return nil
	})
	return result, err
}

func taskReviewVersion(endpoint string, row backupTask) string {
	return openwrt.Revision([]any{endpoint, row})
}

// 只接受用户核对过的单条版本. 从当前远端文件重新解析该任务, 再在本机写锁下核对
// ID 空缺, 时区和可执行程序. 脚本和计划取自已核对的备份条目.
func (m *Manager) RestoreTask(ctx context.Context, id, revision, timezone string) error {
	return m.withRemoteTasks(ctx, func(endpoint string, rows []backupTask) error {
		for _, row := range rows {
			if row.ID != id {
				continue
			}
			if taskReviewVersion(endpoint, row) != revision {
				return ErrChanged
			}
			d := row.definition()
			if d.Validate() != nil {
				return errors.New("当前版本暂不支持此预置任务")
			}
			err := m.tasks.RestoreTask(ctx, tasks.Task{ID: id, Definition: d}, timezone)
			switch {
			case err == nil:
				return nil
			case errors.Is(err, openwrt.ErrTaskChanged):
				return ErrChanged
			case errors.Is(err, openwrt.ErrCronMissing):
				return openwrt.ErrCronMissing
			default:
				return taskStorageError(err)
			}
		}
		return ErrChanged
	})
}
