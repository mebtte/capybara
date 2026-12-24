package rulesync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/tasks"
	"capybara/internal/webdav"
)

type TaskStore interface {
	PendingTaskDeletions() bool
	BackupSnapshot(context.Context) ([]tasks.Task, []openwrt.TaskDeletion, error)
	AcknowledgeDeletions(context.Context, []openwrt.TaskDeletion) error
	RestoreTask(context.Context, tasks.Task, string) error
	Change(context.Context, openwrt.TaskChange) (string, error)
}

func (m *Manager) BindTasks(store TaskStore) { m.tasks = store }

// 删除范围只由自动备份开关和目标目录决定. 更新密码或改变其他任务的 cron 状态可独立进行.
func taskDeleteRevision(c settings) string {
	return openwrt.Revision([]string{"delete-task", c.Endpoint})
}

// 在本地事务完成前保持备份开关与目标目录稳定.
func (m *Manager) DeleteTask(ctx context.Context, id, revision, backupRevision string) error {
	m.taskSettings.Lock()
	defer m.taskSettings.Unlock()
	on, err := m.Job(webdav.Tasks).enabled()
	if err != nil {
		return err
	}
	if on != (backupRevision != "") {
		return openwrt.ErrTaskChanged
	}
	change := openwrt.TaskChange{ID: id, Revision: revision}
	if on {
		c, err := m.load()
		if err != nil || c.Config.Address == "" {
			return ErrStorage
		}
		if taskDeleteRevision(c) != backupRevision {
			return openwrt.ErrTaskChanged
		}
		change.BackupEndpoint = c.Endpoint
	}
	_, err = m.tasks.Change(ctx, change)
	return err
}

// 只有本地成功提交的显式删除才会移除对应的远端记录. 重装后的空列表保留远端全部任务.
// 如果离线删除后又恢复了同一个 ID, 以当前本机定义为准.
func mergeTasks(remote []backupTask, local []tasks.Task, deleted []openwrt.TaskDeletion, endpoint string) ([]backupTask, bool) {
	remove := make(map[string]bool, len(deleted))
	for _, entry := range deleted {
		if entry.Endpoint == endpoint {
			remove[entry.ID] = true
		}
	}
	current := make(map[string]backupTask, len(local))
	for _, t := range local {
		current[t.ID] = exportTask(t)
	}
	out := make([]backupTask, 0, len(remote)+len(local))
	changed := false
	for _, row := range remote {
		if next, ok := current[row.ID]; ok {
			if !sameBackupTask(row, next) {
				changed = true
			}
			out = append(out, next)
			delete(current, row.ID)
		} else if remove[row.ID] {
			changed = true
		} else {
			out = append(out, row)
		}
	}
	for _, t := range local {
		if row, ok := current[t.ID]; ok {
			out = append(out, row)
			changed = true
		}
	}
	return out, changed
}

func sameBackupTask(a, b backupTask) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Action == b.Action && a.Code == b.Code &&
		a.Interpreter == b.Interpreter && a.Timeout == b.Timeout && slices.Equal(a.Plans, b.Plans)
}

func (j Job) readTasks(ctx context.Context, c settings, locked bool) ([]backupTask, string, error) {
	raw, etag, err := j.readRemote(ctx, c.Config, locked)
	if errors.Is(err, webdav.ErrMissing) {
		return []backupTask{}, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	rows, err := decodeBackup(raw)
	return rows, etag, err
}

func (j Job) backupTasks(ctx context.Context, c settings, s *saved, automatic bool) error {
	for range 4 {
		remote, tag, err := j.readTasks(ctx, c, s.LockMethod != "")
		if err != nil {
			return err
		}
		local, deleted, err := j.tasks.BackupSnapshot(ctx)
		if err != nil {
			return taskStorageError(err)
		}
		// 仅手动备份时保留远程副本. 停用前已确认的离线删除留到重新开启后处理.
		if !automatic {
			deleted = nil
		}
		rows, changed := mergeTasks(remote, local, deleted, c.Endpoint)
		if changed || tag == "" {
			body, err := json.MarshalIndent(taskDocument{formatVersion, rows}, "", "  ")
			if err != nil {
				return errTaskFormat
			}
			// 在首个远程写入前持久化重试标记, 恢复时重新核对本机和远端的当前内容.
			s.TaskRetry = automatic
			err = j.writeRemote(ctx, c.Config, s, body, tag)
			if errors.Is(err, webdav.ErrChanged) && s.Owner == "" {
				continue
			}
			if err != nil {
				return err
			}
			// 持锁写入已读回核对. 条件写入也需核对内容, 再确认本轮消费的删除记录.
			if s.LockMethod == "" {
				got, _, err := j.readRemote(ctx, c.Config, false)
				if err != nil {
					return err
				}
				if !bytes.Equal(got, body) {
					continue
				}
			}
		}
		if len(deleted) > 0 {
			if err := j.tasks.AcknowledgeDeletions(ctx, deleted); err != nil {
				return taskStorageError(err)
			}
		}
		s.LastAt = time.Now().Unix()
		return nil
	}
	return webdav.ErrChanged
}

func taskStorageError(err error) error {
	if errors.Is(err, openwrt.ErrTaskBackupSize) {
		return openwrt.ErrTaskBackupSize
	}
	if errors.Is(err, openwrt.ErrTaskPending) {
		return openwrt.ErrTaskPending
	}
	return errors.New("请检查本机任务文件, 任务表和系统恢复状态")
}
