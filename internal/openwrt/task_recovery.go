package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/atomicfile"
	"capybara/internal/layout"
	"capybara/internal/tasks"
)

const (
	taskJournal = "task-pending.json"
	taskCleanup = "task-cleanup.json"
)

type taskRecord struct {
	ID, Before, After, Original string
	Reload, Running, Enabled    bool
	Deletion                    TaskDeletion `json:",omitzero"`
	CancelDeletion              bool         `json:",omitempty"`
}

func (r taskRecord) save(dir string) error {
	data, _ := json.Marshal(r)
	return installManagedFile(filepath.Join(dir, taskJournal), string(data))
}

func loadTaskRecord(dir string) (taskRecord, string, error) {
	var record taskRecord
	var found string
	for _, name := range []string{taskJournal, taskCleanup} {
		_, err := readManagedFile(filepath.Join(dir, name), inspectPrivateRecord, 1024, func(data []byte) bool {
			if found != "" || json.Unmarshal(data, &record) != nil {
				return false
			}
			canonical, _ := json.Marshal(record)
			return string(canonical) == string(data) && tasks.ValidID(record.ID) && ValidRevision(record.Original) &&
				(record.Deletion == (TaskDeletion{}) || record.After == "" && record.Deletion.ID == record.ID && record.Deletion.valid()) &&
				(!record.CancelDeletion || record.Before == "") &&
				(record.Before != "" || record.After != "") &&
				(record.Before == "" || tasks.ValidRevision(record.Before)) &&
				(record.After == "" || tasks.ValidRevision(record.After))
		})
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrInvalid) {
			return record, "", ErrCronConflict
		}
		if err != nil {
			return record, "", err
		}
		found = name
	}
	return record, found, nil
}

func (m *TaskManager) readEntry(dir, id string) (taskEntry, error) {
	file, err := readCronFile(m.path)
	if err != nil {
		return taskEntry{}, err
	}
	return currentTask(dir, file.body, id)
}

// 以落盘的任务表为提交点. 先核对脚本和受管命令, 第三种版本由管理员处理.
func (m *TaskManager) resumeTask(ctx context.Context, h tasks.History) error {
	r, phase, err := loadTaskRecord(h.Dir)
	if err != nil || phase == "" {
		return err
	}
	e, err := m.readEntry(h.Dir, r.ID)
	if err != nil {
		return err
	}
	applied := e.Revision == r.After
	if !applied && e.Revision != r.Before {
		return ErrCronConflict
	}
	if phase == taskCleanup {
		return r.clean(h, applied)
	}
	if r.Reload {
		enable := r.enableCron(e.Task)
		state, err := m.state(ctx)
		if err != nil && !(errors.Is(err, ErrCronMissing) && !enable) {
			return err
		}
		if !applied {
			// 回滚过程中断时恢复原服务状态. 若已有其它计划变化, 保留此后启用的服务.
			file, readErr := readCronFile(m.path)
			if readErr != nil {
				return readErr
			}
			if Revision(file.body) == r.Original && err == nil {
				if !m.restore(ctx, cronState{running: r.Running, enabled: r.Enabled}, true) {
					return ErrCronRollback
				}
			} else if state.running {
				if err = m.start(ctx, "reload"); err != nil {
					return err
				}
			}
		} else if r.Running && !state.running && !enable {
			// 停用或删除时若在重载中断, 其它任务仍依赖原来运行的 cron.
			if err = m.start(ctx, "start"); err != nil {
				return err
			}
		} else if err = m.apply(ctx, state, enable, true); err != nil {
			return err
		}
	}
	return m.finishTask(h, r, applied)
}

func (m *TaskManager) finishTask(h tasks.History, r taskRecord, applied bool) error {
	e, err := m.readEntry(h.Dir, r.ID)
	if err != nil {
		return err
	}
	expected := r.Before
	if applied {
		expected = r.After
	}
	if e.Revision != expected {
		return ErrCronConflict
	}
	// 同步提交指针后才可清理旧脚本. 恢复时如仅剩清理, 保留最新的 cron 服务状态.
	if err = syncConfigDir(filepath.Dir(m.path)); err != nil {
		return err
	}
	if err = atomicfile.RenameNew(filepath.Join(h.Dir, taskJournal), filepath.Join(h.Dir, taskCleanup)); err != nil {
		return err
	}
	return r.clean(h, applied)
}

func (r taskRecord) clean(h tasks.History, applied bool) error {
	if err := syncConfigDir(h.Dir); err != nil {
		return err
	}
	obsolete := r.After
	if applied {
		obsolete = r.Before
	}
	if obsolete != "" && r.Before != r.After {
		// 中断后只移除完整匹配的旧版本, 保护用户在配置目录中做的修改.
		if _, err := readTask(h.Dir, r.ID, obsolete); err == nil {
			if err = os.Remove(scriptPath(h.Dir, r.ID, obsolete)); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if applied && r.After == "" {
		if err := h.Delete(r.ID); err != nil {
			return err
		}
	}
	if err := syncConfigDir(h.Dir); err != nil {
		return err
	}
	latest, phase, err := loadTaskRecord(h.Dir)
	if err != nil {
		return err
	}
	if latest != r || phase != taskCleanup {
		return ErrCronConflict
	}
	// 任务表确认提交后才更新远程删除队列. 队列先于事务清理落盘, 中断后按同一标识重放.
	if applied {
		if err = r.commitDeletions(h.Dir); err != nil {
			return err
		}
	}
	if err = os.Remove(filepath.Join(h.Dir, taskCleanup)); err != nil {
		return err
	}
	return syncConfigDir(h.Dir)
}

// 固件备份与配置写入互斥. 仅备份当前任务表引用的正式脚本.
func TaskBackupFiles(root string) ([]string, error) {
	dir, err := layout.DataDir(root)
	if err != nil {
		return nil, err
	}
	if _, phase, err := loadTaskRecord(dir); err != nil || phase != "" {
		return nil, ErrTaskPending
	}
	file, err := readCronFile(filepath.Join(root, RootCrontabPath))
	if err != nil {
		return nil, err
	}
	entries, err := taskEntries(dir, file.body, "")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		files = append(files, filepath.Base(scriptPath(dir, e.ID, e.Revision)))
	}
	return files, nil
}
