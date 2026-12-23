package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"capybara/internal/layout"
	"capybara/internal/tasks"
)

const (
	taskDeletionsFile = "webdav-task-deletions.json"
	maxTaskDeletions  = 1 << 14
)

// Endpoint 绑定首次确认的 WebDAV 目录和账号, Token 区分同一任务恢复后发生的新删除.
type TaskDeletion struct {
	ID       string `json:"id"`
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
}

func (d TaskDeletion) valid() bool {
	return tasks.ValidID(d.ID) && ValidRevision(d.Endpoint) && ValidRevision(d.Token)
}

// 启动检查只探测待删除记录. 后台持锁重新核对内容和当前生效的任务.
func (m *TaskManager) PendingTaskDeletions() bool {
	dir, err := layout.DataDir(m.root)
	if err != nil {
		return false
	}
	_, err = os.Lstat(filepath.Join(dir, taskDeletionsFile))
	return err == nil
}

func readTaskDeletions(dir string) ([]TaskDeletion, error) {
	var queue []TaskDeletion
	_, err := readManagedFile(filepath.Join(dir, taskDeletionsFile), inspectPrivateRecord, 3<<20, func(data []byte) bool {
		if json.Unmarshal(data, &queue) != nil || len(queue) == 0 || len(queue) > maxTaskDeletions {
			return false
		}
		for _, d := range queue {
			if !d.valid() {
				return false
			}
		}
		canonical, _ := json.Marshal(queue)
		return bytes.Equal(canonical, data)
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrInvalid) {
		return nil, ErrCronConflict
	}
	return queue, err
}

// 在修改任务表前核对队列容量. 恢复成功才撤销同 ID 的旧删除, 包括关闭自动备份期间的恢复.
func (r *taskRecord) prepareDeletions(dir string, change TaskChange) error {
	if !change.restoring && change.BackupEndpoint == "" {
		return nil
	}
	old, err := readTaskDeletions(dir)
	if err != nil {
		return err
	}
	if change.restoring {
		r.CancelDeletion = slices.ContainsFunc(old, func(d TaskDeletion) bool { return d.ID == r.ID })
		return nil
	}
	r.Deletion = TaskDeletion{ID: r.ID, Endpoint: change.BackupEndpoint, Token: taskToken()}
	if len(old) >= maxTaskDeletions && !slices.ContainsFunc(old, r.Deletion.matches) {
		return errors.New("请先完成积压的 WebDAV 任务备份")
	}
	return nil
}

func (d TaskDeletion) matches(other TaskDeletion) bool {
	return d.ID == other.ID && d.Endpoint == other.Endpoint
}

func (r taskRecord) commitDeletions(dir string) error {
	if !r.CancelDeletion && r.Deletion.ID == "" {
		return nil
	}
	old, err := readTaskDeletions(dir)
	if err != nil {
		return err
	}
	next := slices.Clone(old)
	if r.CancelDeletion {
		next = slices.DeleteFunc(next, func(d TaskDeletion) bool { return d.ID == r.ID })
	} else if i := slices.IndexFunc(next, r.Deletion.matches); i >= 0 {
		next[i] = r.Deletion
	} else {
		next = append(next, r.Deletion)
	}
	return replaceTaskDeletions(dir, old, next)
}

// 网络请求结束后再获取写锁, 仅确认本次快照中的完整标识, 保留上传期间的删除.
func (m *TaskManager) AcknowledgeDeletions(ctx context.Context, done []TaskDeletion) error {
	if len(done) == 0 {
		return nil
	}
	ack := make(map[TaskDeletion]bool, len(done))
	for _, d := range done {
		ack[d] = true
	}
	return m.editTasks(ctx, func(h tasks.History, _ cronFile) error {
		old, err := readTaskDeletions(h.Dir)
		if err != nil {
			return err
		}
		next := slices.DeleteFunc(slices.Clone(old), func(d TaskDeletion) bool { return ack[d] })
		return replaceTaskDeletions(h.Dir, old, next)
	})
}

// 调用方持有任务写锁. 先同步同目录私有文件, 再核对原队列并原子替换.
func replaceTaskDeletions(dir string, old, next []TaskDeletion) error {
	if slices.Equal(old, next) {
		return nil
	}
	if len(next) > maxTaskDeletions {
		return ErrCronConflict
	}
	path := filepath.Join(dir, taskDeletionsFile)
	var tmp string
	if len(next) > 0 {
		data, _ := json.Marshal(next)
		if len(old) == 0 {
			return installManagedFile(path, string(data))
		}
		f, err := os.CreateTemp(dir, ".webdav-")
		if err != nil {
			return err
		}
		tmp = f.Name()
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
		info, statErr := f.Stat()
		err = errors.Join(err, f.Close())
		if statErr != nil || info.Mode() != 0600 || !sameManagedFile(tmp, info, 1) {
			return os.ErrPermission
		}
		defer os.Remove(tmp)
		if err != nil {
			return err
		}
	}
	current, err := readTaskDeletions(dir)
	if err != nil {
		return err
	}
	if !slices.Equal(current, old) {
		return ErrCronConflict
	}
	if tmp == "" {
		err = os.Remove(path)
	} else {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return err
	}
	return syncConfigDir(dir)
}
