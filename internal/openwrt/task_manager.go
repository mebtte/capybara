package openwrt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"capybara/internal/layout"
	"capybara/internal/tasks"
)

var (
	ErrTaskChanged  = errors.New("task changed")
	ErrTaskInvalid  = errors.New("invalid task")
	ErrTaskPending  = errors.New("task recovery pending")
	ErrTaskNotFound = errors.New("task not found")
)

type TaskManager struct {
	cronManager
	root  string
	clock func(context.Context) (time.Time, string, error)
}

func NewTaskManager(c *Client) *TaskManager {
	return &TaskManager{cronManager{c, RootCrontabPath}, "/", tasks.RouterTime}
}

// 与安装迁移共用真实数据目录. 面板写入取得独占锁, 独立执行器共享读取直到登记运行记录.
func (m *TaskManager) acquire(ctx context.Context, mode int) (tasks.History, func(), error) {
	dir, err := layout.DataDir(m.root)
	h := tasks.History{Dir: dir}
	if err != nil {
		return h, nil, err
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return h, nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB)
		if err == nil {
			return h, func() { f.Close() }, nil
		}
		if mode&syscall.LOCK_NB != 0 || !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return h, nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return h, nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (m *TaskManager) executable(path string) bool {
	info, err := m.client.stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

func (m *TaskManager) actionAvailable(action string) bool {
	return action == "" || action == tasks.ActionReboot && m.executable("/bin/ubus")
}

func (m *TaskManager) interpreters() []string {
	out := []string{}
	for _, key := range []string{"sh", "bash", "python3"} {
		if m.executable(tasks.InterpreterPath(key)) {
			out = append(out, key)
		}
	}
	return out
}

type TaskChange struct {
	ID, Revision, Timezone string
	Definition             *tasks.Definition
	Repair                 bool
	BackupEndpoint         string // 删除确认时由服务端绑定的 WebDAV 端点.
	restoring              bool
}

// 迁移与用户写入共用锁和恢复入口. 锁内重新读取任务表, 直到服务核验和清理完成.
func (m *TaskManager) editTasks(ctx context.Context, edit func(tasks.History, cronFile) error) error {
	unlock, err := lockTimezone(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err = m.resumeTimezone(ctx); err != nil {
		return err
	}
	h, release, err := m.acquire(ctx, syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer release()
	if err = m.resumeTask(ctx, h); err != nil {
		return errors.Join(ErrTaskPending, err)
	}
	old, err := readCronFile(m.path)
	if err != nil {
		return err
	}
	return edit(h, old)
}

func taskToken() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (m *TaskManager) Change(ctx context.Context, change TaskChange) (string, error) {
	if change.BackupEndpoint != "" && (change.Definition != nil || change.Repair || !ValidRevision(change.BackupEndpoint)) {
		return "", ErrTaskInvalid
	}
	if change.ID == "" && change.Revision == "" && change.Definition != nil {
		change.ID = taskToken()
	} else if !tasks.ValidID(change.ID) || !tasks.ValidRevision(change.Revision) {
		return "", ErrTaskInvalid
	}
	return change.ID, m.applyTaskChange(ctx, change)
}

func (m *TaskManager) applyTaskChange(ctx context.Context, change TaskChange) error {
	return m.editTasks(ctx, func(h tasks.History, old cronFile) error {
		e, err := currentTask(h.Dir, old.body, change.ID)
		if err != nil {
			return err
		}
		if e.Revision != change.Revision {
			return ErrTaskChanged
		}
		next, script, err := m.prepareTask(ctx, h, e.Task, change)
		if err != nil {
			return err
		}
		return m.commitTask(ctx, h, old, e, next, script, change)
	})
}

func (m *TaskManager) prepareTask(ctx context.Context, h tasks.History, e tasks.Task, change TaskChange) (tasks.Task, string, error) {
	next := tasks.Task{ID: change.ID}
	var script string
	switch {
	case change.Repair:
		if !scheduledTask(e) {
			return next, "", ErrTaskChanged
		}
		next = e
	case change.Definition != nil:
		next.Definition = *change.Definition
		// 同一任务的历史和手动确认始终对应同一类操作.
		if e.ID != "" && e.Action != next.Action || next.Plans == nil || next.Validate() != nil {
			return next, "", ErrTaskInvalid
		}
		_, zone, err := m.clock(ctx)
		if err != nil {
			return next, "", err
		}
		if zone != change.Timezone {
			return next, "", ErrTaskChanged
		}
		if next.Action == "" && !slices.Contains(m.interpreters(), next.Interpreter) {
			if e.Interpreter != next.Interpreter || scheduledTask(next) {
				return next, "", ErrCronMissing
			}
		}
		script, next.Revision = taskScript(next.Definition)
	default:
		if busy, err := h.Busy(change.ID); err != nil {
			return next, "", err
		} else if busy {
			return next, "", tasks.ErrBusy
		}
	}
	return next, script, nil
}

// 先发布新定义, 再通过原子替换任务表切换版本. 直到服务核验成功才清理旧文件.
func (m *TaskManager) commitTask(ctx context.Context, h tasks.History, old cronFile, e taskEntry, next tasks.Task, script string, change TaskChange) error {
	if (e.ID == "" || scheduledTask(next)) && !m.actionAvailable(next.Action) {
		return ErrCronMissing
	}
	id := next.ID
	block := ""
	if next.Revision != "" {
		block = taskBlock(next)
	}
	path := scriptPath(h.Dir, id, next.Revision)
	installing := script != "" && e.Revision != next.Revision
	target := cronFile{exists: true, body: e.replace(old.body, block)}
	record := taskRecord{ID: id, Before: e.Revision, After: next.Revision,
		Original: Revision(old.body), Reload: scheduledTask(e.Task) || scheduledTask(next)}
	if err := record.prepareDeletions(h.Dir, change); err != nil {
		return err
	}
	enable := record.enableCron(next)
	var state cronState
	if record.Reload {
		if scheduledTask(next) && !m.executable(layout.Bin) {
			return ErrCronMissing
		}
		var err error
		state, err = m.state(ctx)
		if err != nil && (!errors.Is(err, ErrCronMissing) || enable) {
			return err
		}
		record.Running, record.Enabled = state.running, state.enabled
	} else if old == target {
		return nil
	}
	if !layout.TrustedDir(filepath.Dir(m.path)) {
		return ErrCronConflict
	}
	if len(target.body) > maxResponse {
		return ErrTaskInvalid
	}
	if installing {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return ErrCronConflict
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := record.save(h.Dir); err != nil {
		return errors.Join(ErrTaskPending, err)
	}
	var err error
	if installing {
		err = installManagedFile(path, script)
	}
	if err == nil {
		err = m.commit(ctx, old, target, state, enable)
	}
	// 服务操作完成后再读实际指针. 回滚失败时保留记录, 由同一恢复入口重新核对.
	if errors.Is(err, ErrCronRollback) {
		return errors.Join(ErrTaskPending, err)
	}
	if err == nil && enable {
		current, check := m.state(context.WithoutCancel(ctx), layout.Bin)
		if check != nil {
			return errors.Join(ErrTaskPending, check)
		}
		if !current.enabled || !current.running {
			return errors.Join(ErrTaskPending, ErrCronStopped)
		}
	}
	if check := m.finishTask(h, record, err == nil); check != nil {
		return errors.Join(ErrTaskPending, check, err)
	}
	return err
}

func (m *TaskManager) Recover(ctx context.Context) error {
	dir, err := layout.DataDir(m.root)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(dir, taskJournal)); os.IsNotExist(err) {
		if _, err = os.Lstat(filepath.Join(dir, taskCleanup)); os.IsNotExist(err) {
			return nil
		}
	}
	unlock, err := lockTimezone(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	h, release, err := m.acquire(ctx, syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer release()
	return m.resumeTask(ctx, h)
}
