package rulesync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/tasks"
	"capybara/internal/webdav"
)

type backupFixture struct {
	*device
	on      bool
	local   []tasks.Task
	deleted []openwrt.TaskDeletion
}

func (d *backupFixture) TaskBackupEnabled() (bool, error) { return d.on, nil }
func (d *backupFixture) TaskBackupSchedule(context.Context) (openwrt.RuleSyncSchedule, error) {
	return openwrt.RuleSyncSchedule{Enabled: d.on, Revision: openwrt.Revision(d.on)}, nil
}
func (d *backupFixture) SetTaskBackupSchedule(_ context.Context, on bool, expected string) error {
	if expected != openwrt.Revision(d.on) {
		return ErrChanged
	}
	d.on = on
	return nil
}
func (d *backupFixture) PendingTaskDeletions() bool { return len(d.deleted) > 0 }
func (d *backupFixture) BackupSnapshot(context.Context) ([]tasks.Task, []openwrt.TaskDeletion, error) {
	return slices.Clone(d.local), slices.Clone(d.deleted), nil
}
func (d *backupFixture) AcknowledgeDeletions(_ context.Context, done []openwrt.TaskDeletion) error {
	d.deleted = slices.DeleteFunc(d.deleted, func(item openwrt.TaskDeletion) bool { return slices.Contains(done, item) })
	return nil
}
func (d *backupFixture) Change(_ context.Context, change openwrt.TaskChange) (string, error) {
	for i, t := range d.local {
		if t.ID == change.ID && t.Revision == change.Revision {
			if change.BackupEndpoint != "" {
				d.deleted = append(d.deleted, openwrt.TaskDeletion{ID: t.ID, Endpoint: change.BackupEndpoint, Token: newRevision()})
			}
			d.local = slices.Delete(d.local, i, i+1)
			return t.ID, nil
		}
	}
	return "", openwrt.ErrTaskChanged
}
func (d *backupFixture) RestoreTask(_ context.Context, t tasks.Task, timezone string) error {
	if timezone != "UTC" || slices.ContainsFunc(d.local, func(item tasks.Task) bool { return item.ID == t.ID }) {
		return openwrt.ErrTaskChanged
	}
	d.local = append(d.local, t)
	return nil
}
func (dir *directory) taskRouter(t *testing.T) (*Manager, *backupFixture) {
	m, base := dir.connect(t)
	d := &backupFixture{device: base}
	m.device = d
	m.BindTasks(d)
	return m, d
}

const taskName = "tasks.json"
const remoteScript = `{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"磁盘","code":"df -h /","interpreter":"sh","timeout":10,"plans":[{"kind":"daily","cron":"0 8 * * *"}]}`
const remoteReboot = `{"id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","name":"重启","action":"reboot","plans":[{"kind":"daily","cron":"0 4 * * *"}]}`

func taskFile(rows ...string) string {
	return `{"version":1,"tasks":[` + strings.Join(rows, ",") + `]}`
}

func TestTaskBackupReview(t *testing.T) {
	ctx := t.Context()
	dir := newDirectory(t)
	m, d := dir.taskRouter(t)
	j := m.Job(webdav.Tasks)
	dir.files[taskName] = taskFile(remoteScript, remoteReboot)
	// 重装后可以在关闭自动备份的状态下查看. 开启时保留远程副本.
	preview, err := m.RemoteTasks(ctx)
	if err != nil || len(preview) != 2 || preview[0].Local || preview[0].Code != "df -h /" || preview[1].Action != "reboot" {
		t.Fatal(preview, err)
	}
	run(t, j, "enable")
	if len(d.local) != 0 || dir.files[taskName] != taskFile(remoteScript, remoteReboot) {
		t.Fatal(d.local, dir.files)
	}
	dir.files[taskName] = taskFile(strings.Replace(remoteScript, "df -h /", "df /", 1), remoteReboot)
	restore := func(v RemoteTask, zone string) error { return m.RestoreTask(ctx, v.ID, v.Revision, zone) }
	if err = restore(preview[0], "UTC"); !errors.Is(err, ErrChanged) {
		t.Fatal("stale script", err)
	}
	if err = restore(preview[1], "UTC"); err != nil {
		t.Fatal("unrelated change", err)
	}
	if err = restore(preview[1], "UTC"); !errors.Is(err, ErrChanged) {
		t.Fatal("duplicate", err)
	}
	preview, err = m.RemoteTasks(ctx)
	if err != nil || !preview[1].Local || preview[0].Local {
		t.Fatal(preview, err)
	}
	if err = restore(preview[0], "Asia/Shanghai"); !errors.Is(err, ErrChanged) {
		t.Fatal("changed timezone", err)
	}
	if err = restore(preview[0], "UTC"); err != nil {
		t.Fatal(err)
	}
	if len(d.local) != 2 || d.local[0].ID != preview[1].ID || d.local[0].Action != "reboot" || d.local[0].Code != "" || d.local[1].Code != "df /" || d.local[1].ID != preview[0].ID {
		t.Fatal(d.local)
	}
	for _, task := range d.local {
		if len(task.Plans) != 1 || task.Plans[0].Enabled {
			t.Fatal(task)
		}
	}
}

func TestTaskBackupOneWay(t *testing.T) {
	for _, method := range []webdav.LockMethod{"", webdav.LockMove, webdav.LockCopy} {
		ctx := t.Context()
		dir := newDirectory(t)
		dir.lockMethod = method
		m, d := dir.taskRouter(t)
		j := m.Job(webdav.Tasks)
		dir.files[taskName] = taskFile(remoteReboot)
		id := strings.Repeat("a", 32)
		d.local = []tasks.Task{{ID: id, Revision: strings.Repeat("9", 64), Definition: tasks.Definition{Name: "磁盘", Interpreter: "sh", Timeout: 10, Code: "original", Plans: []tasks.Plan{{Kind: "daily", Cron: "0 8 * * *", Enabled: true}}}}}
		off := status(t, j)
		on := run(t, j, "enable")
		body := dir.files[taskName]
		if !strings.Contains(body, "original") || !strings.Contains(body, "reboot") || strings.Contains(body, "enabled") || strings.Contains(body, "revision") || len(d.local) != 1 {
			t.Fatal(body)
		}
		path, _ := m.path(j.file())
		state, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(state), "original") {
			t.Fatal(string(state), err)
		}
		// 本地修改覆盖同 ID 的远端内容, 仅远程的记录保持原样.
		dir.files[taskName] = taskFile(remoteScript, remoteReboot)
		d.local[0].Code = "latest"
		run(t, j, "sync")
		body = dir.files[taskName]
		if !strings.Contains(body, "latest") || strings.Contains(body, "df -h") || len(d.local) != 1 || d.local[0].Code != "latest" {
			t.Fatal(body)
		}
		rev := d.local[0].Revision
		if err := m.DeleteTask(ctx, id, rev, off.DeleteRevision); !errors.Is(err, openwrt.ErrTaskChanged) {
			t.Fatal("stale settings", err)
		}
		dir.offline = true
		if err := m.DeleteTask(ctx, id, rev, on.DeleteRevision); err != nil {
			t.Fatal(err)
		}
		if j.Auto(ctx) == nil || status(t, j).Error == "" || len(d.deleted) != 1 {
			t.Fatal("expected offline deletion")
		}
		// 断网重启, 自动重试只处理该端点已确认的删除.
		restart := New(m.root, d, d)
		restart.BindTasks(d)
		if restart.Recover(ctx) == nil || len(d.deleted) != 1 {
			t.Fatal("lost pending deletion")
		}
		dir.offline = false
		for range 2 {
			if err := restart.Recover(ctx); err != nil {
				t.Fatal(err)
			}
		}
		body = dir.files[taskName]
		if strings.Contains(body, id) || !strings.Contains(body, "reboot") || len(d.deleted) != 0 || status(t, j).Error != "" {
			t.Fatal(dir.files, d.deleted)
		}
	}
}

func TestTaskBackupRetargetAndConcurrentWrite(t *testing.T) {
	ctx := t.Context()
	dir := newDirectory(t)
	m, d := dir.taskRouter(t)
	j := m.Job(webdav.Tasks)
	other := newDirectory(t)
	c, _ := m.load()
	dir.files[taskName] = taskFile(remoteScript)
	dir.competing = taskFile(remoteScript, remoteReboot)
	d.local = []tasks.Task{{ID: newRevision(), Definition: tasks.Definition{Name: "本机", Action: "reboot", Plans: []tasks.Plan{}}}}
	run(t, j, "enable")
	if rows, err := decodeBackup([]byte(dir.files[taskName])); err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	cfg := webdav.Config{Address: other.url}
	if _, err := m.Configure(ctx, "save", c.Revision, cfg); err == nil {
		t.Fatal("new destination needs confirmation")
	}
	if _, err := m.Configure(ctx, "clear", c.Revision, webdav.Config{}); err == nil {
		t.Fatal("cleared enabled destination")
	}
	run(t, j, "disable")
	old, err := m.RemoteTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d.deleted = []openwrt.TaskDeletion{{ID: old[0].ID, Endpoint: c.Endpoint, Token: newRevision()}}
	if _, err = m.Configure(ctx, "save", c.Revision, cfg); err != nil {
		t.Fatal(err)
	}
	other.files[taskName] = taskFile(remoteScript)
	if err = m.RestoreTask(ctx, old[0].ID, old[0].Revision, "UTC"); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	run(t, j, "enable")
	if !strings.Contains(other.files[taskName], old[0].ID) || len(d.deleted) != 0 {
		t.Fatal(other.files, d.deleted)
	}
}

func TestTaskBackupUnknownPreset(t *testing.T) {
	dir := newDirectory(t)
	m, d := dir.taskRouter(t)
	dir.files[taskName] = taskFile(strings.Replace(remoteReboot, "reboot", "future-action", 1), remoteScript)
	list, err := m.RemoteTasks(t.Context())
	if err != nil || list[0].Action != "future-action" {
		t.Fatal(list, err)
	}
	if err := m.RestoreTask(t.Context(), list[0].ID, list[0].Revision, "UTC"); err == nil || len(d.local) != 0 {
		t.Fatal("unsupported preset", err)
	}
	body, err := json.Marshal(list)
	if err != nil || !strings.Contains(string(body), `"action":"future-action"`) {
		t.Fatal(string(body), err)
	}
}

func TestTaskBackupRestartBeforeUpload(t *testing.T) {
	ctx := t.Context()
	dir := newDirectory(t)
	m, d := dir.taskRouter(t)
	id := newRevision()
	d.local = []tasks.Task{{ID: id, Revision: strings.Repeat("7", 64), Definition: tasks.Definition{Name: "本机", Action: "reboot", Plans: []tasks.Plan{}}}}
	j := m.Job(webdav.Tasks)
	on := run(t, j, "enable")
	c, _ := m.load()
	c.Config.Username = "user"
	if _, err := m.Configure(ctx, "save", c.Revision, c.Config); err == nil {
		t.Fatal("changed account while enabled")
	}
	// 旧连接允许在开启时单独更新密码. 删除目标校验与凭据版本相互独立.
	run(t, j, "disable")
	if _, err := m.Configure(ctx, "save", c.Revision, c.Config); err != nil {
		t.Fatal(err)
	}
	current := run(t, j, "enable")
	c, _ = m.load()
	c.Config.Password = "changed"
	if _, err := m.Configure(ctx, "save", c.Revision, c.Config); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteTask(ctx, id, d.local[0].Revision, on.DeleteRevision); !errors.Is(err, openwrt.ErrTaskChanged) {
		t.Fatal("stale endpoint", err)
	}
	if err := m.DeleteTask(ctx, id, d.local[0].Revision, current.DeleteRevision); err != nil {
		t.Fatal(err)
	}
	restart := New(m.root, d, d)
	restart.BindTasks(d)
	if err := restart.RecoverOnStart(ctx); !errors.Is(err, ErrBusy) || len(d.deleted) != 1 || !strings.Contains(dir.files[taskName], id) {
		t.Fatal("startup should defer queued deletion", err, dir.files)
	}
	if err := restart.Recover(ctx); err != nil || len(d.deleted) != 0 || strings.Contains(dir.files[taskName], id) {
		t.Fatal(err, dir.files)
	}
	if err := restart.RecoverOnStart(ctx); err != nil {
		t.Fatal(err)
	}
}
