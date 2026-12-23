package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/rulesync"
	"capybara/internal/tasks"
)

type backupDevice struct {
	*davDevice
	on bool
}

func (d *backupDevice) TaskBackupEnabled() (bool, error) { return d.on, nil }
func (d *backupDevice) TaskBackupSchedule(context.Context) (openwrt.RuleSyncSchedule, error) {
	return openwrt.RuleSyncSchedule{Enabled: d.on, Revision: openwrt.Revision(d.on)}, nil
}
func (d *backupDevice) SetTaskBackupSchedule(_ context.Context, on bool, rev string) error {
	if openwrt.Revision(d.on) != rev {
		return openwrt.ErrRuleSyncChanged
	}
	d.on = on
	return nil
}

type backupStore struct {
	fakeTasks
	mu      sync.Mutex
	local   []tasks.Task
	deleted []openwrt.TaskDeletion
}

func (s *backupStore) PendingTaskDeletions() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.deleted) > 0
}
func (s *backupStore) BackupSnapshot(context.Context) ([]tasks.Task, []openwrt.TaskDeletion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.local, s.deleted, nil
}
func (s *backupStore) AcknowledgeDeletions(_ context.Context, done []openwrt.TaskDeletion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(done) == 1 && len(s.deleted) == 1 && done[0] == s.deleted[0] {
		s.deleted = nil
	}
	return nil
}
func (s *backupStore) Change(ctx context.Context, c openwrt.TaskChange) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.fakeTasks.Change(ctx, c)
	if c.Definition != nil {
		s.local = []tasks.Task{{ID: id, Definition: *c.Definition}}
	} else {
		s.local = nil
		s.deleted = []openwrt.TaskDeletion{{ID: c.ID, Endpoint: c.BackupEndpoint, Token: openwrt.Revision(c.ID)}}
	}
	return id, err
}
func (s *backupStore) RestoreTask(_ context.Context, t tasks.Task, timezone string) error {
	if s.failure != nil {
		return s.failure
	}
	if timezone != "UTC" || len(s.local) > 0 {
		return openwrt.ErrTaskChanged
	}
	s.local = []tasks.Task{t}
	return nil
}

func newBackupAPI(t *testing.T) (davAPI, *backupStore) {
	f := newDavAPI(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, layout.DataLink), 0700); err != nil {
		t.Fatal(err)
	}
	s := new(backupStore)
	f.h.runtime.Tasks = s
	f.h.dav = rulesync.New(root, &backupDevice{davDevice: f.device}, f.device)
	f.h.dav.BindTasks(s)
	return f, s
}

func TestTaskBackupAuthorization(t *testing.T) {
	f, _ := newBackupAPI(t)
	for _, path := range []string{taskBackupPath, taskRemotePath, taskRestorePath} {
		for _, tc := range []struct {
			cookie  *http.Cookie
			headers func(http.Header)
			code    int
		}{
			{nil, archiveHeaders, 401}, {f.cookie, nil, 403},
			{f.cookie, func(h http.Header) { archiveHeaders(h); h.Set("Origin", "https://other.invalid") }, 403},
			{f.cookie, func(h http.Header) { archiveHeaders(h); h.Set("Content-Type", "text/plain") }, 415},
		} {
			w := settingRequest(f.h, tc.cookie, path, "POST", "{}", tc.headers)
			if w.Code != tc.code {
				t.Fatal(path, w.Code)
			}
		}
		f.send(t, path+"?extra=1", "{}", 400, nil)
		f.send(t, path, `{"extra":true}`, 400, nil)
		if path != taskBackupPath {
			f.send(t, path, "", 405, nil)
		}
	}
	f.send(t, taskRemotePath, "{}", 400, nil)
}

const backedUpScript = `{"version":1,"tasks":[{"id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","name":"示例","interpreter":"sh","timeout":1,"code":"echo remote","plans":[{"kind":"hour","cron":"3 * * * *"}]}]}`

func TestTaskBackupAPIReview(t *testing.T) {
	site := newDavSite(t, nil)
	f, store := newBackupAPI(t)
	f.settings(t, davConfig("save", f.settings(t, "").Revision, site.url+"/cloud", "admin", davSecret))
	var list struct {
		Tasks []struct {
			ID, Name, Revision, Code string
			Local                    bool
			Plans                    []map[string]any
		}
	}
	// 签名下载链接返回 404 时应报告下载错误. 原目录返回 404 才能当作空列表.
	f.send(t, taskRemotePath, "{}", 400, nil)
	site.files.Store("/cloud/tasks.json", `{"version":1,"tasks":[]}`)
	f.send(t, taskRemotePath, "{}", 200, &list)
	if list.Tasks == nil || len(list.Tasks) != 0 {
		t.Fatal(list)
	}
	const file = "/cloud/tasks.json"
	site.files.Store(file, backedUpScript)
	f.send(t, taskRemotePath, "{}", 200, &list)
	if len(list.Tasks) != 1 {
		t.Fatal(list)
	}
	row := list.Tasks[0]
	if !openwrt.ValidRevision(row.Revision) || row.Local || row.Code != "echo remote" || len(row.Plans) != 1 || len(row.Plans[0]) != 2 {
		t.Fatal(row)
	}
	body := fmt.Sprintf(`{"id":%q,"revision":%q,"timezone":"UTC"}`, row.ID, row.Revision)
	for _, key := range []string{`"enabled":true`, `"code":"echo injected"`, `"id":"another"`, `"action":"reboot"`} {
		f.send(t, taskRestorePath, "{"+key+","+body[1:], 400, nil)
	}
	site.files.Store(file, strings.Replace(backedUpScript, "echo remote", "echo edited", 1))
	f.send(t, taskRestorePath, body, 412, nil)
	if len(store.local) != 0 {
		t.Fatal("stale restore")
	}
	f.send(t, taskRemotePath, "{}", 200, &list)
	body = strings.Replace(body, row.Revision, list.Tasks[0].Revision, 1)
	store.failure = openwrt.ErrCronMissing
	f.send(t, taskRestorePath, body, 424, nil)
	store.failure = nil
	f.send(t, taskRestorePath, body, 200, nil)
	f.send(t, taskRestorePath, body, 412, nil)
	f.send(t, taskRemotePath, "{}", 200, &list)
	if !list.Tasks[0].Local || len(store.local) != 1 || store.local[0].Code != "echo edited" || store.local[0].Plans[0].Enabled || store.starts != 0 {
		t.Fatal(store.local, list)
	}
}

func TestTaskBackupAfterSaveDelete(t *testing.T) {
	// 在上传途中保存新版本, 下一轮重读最新任务. 再核对删除只影响本机对应的 ID.
	const file = "/dav/tasks.json"
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	pause := sync.OnceFunc(func() { close(started); <-resume })
	site := newDavSite(t, func(path string) {
		if path == file {
			pause()
		}
	})
	site.files.Store(file, backedUpScript)
	f, store := newBackupAPI(t)
	t.Cleanup(release)
	f.settings(t, davConfig("save", f.settings(t, "").Revision, site.url+"/dav", "admin", davSecret))
	f.send(t, tasksPath+"/save", sampleTask, 200, nil)
	off := f.status(t, taskBackupPath, "")
	command := func(action, rev string) string { return fmt.Sprintf(`{"action":%q,"revision":%q}`, action, rev) }
	on := f.status(t, taskBackupPath, command("enable", off.Revision))
	if !on.Enabled || !on.Running {
		t.Fatal(on)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("no backup")
	}
	f.send(t, taskBackupPath, command("sync", on.Revision), 423, nil)
	f.send(t, tasksPath+"/save", strings.Replace(sampleTask, "printf example", "echo updated", 1), 200, nil)
	release()
	f.h.davTasks.wg.Wait()
	site.check(t, file, "echo updated")
	site.check(t, file, "echo remote")
	for _, action := range []string{"resolve", "restore"} {
		f.send(t, taskBackupPath, command(action, on.Revision), 400, nil)
	}
	del := fmt.Sprintf(`{"id":%q,"revision":%q`, strings.Repeat("a", 32), strings.Repeat("1", 64))
	f.send(t, tasksPath+"/delete", del+"}", 412, nil)
	f.send(t, tasksPath+"/delete", del+`,"backupRevision":"`+off.Revision+`"}`, 412, nil)
	f.send(t, tasksPath+"/delete", del+`,"backupRevision":"`+on.DeleteRevision+`"}`, 204, nil)
	f.h.davTasks.wg.Wait()
	site.check(t, file, "echo remote")
	got, _ := site.files.Load(file)
	if strings.Contains(got.(string), "echo updated") || len(store.deleted) != 0 || !openwrt.ValidRevision(store.change.BackupEndpoint) {
		t.Fatal(got, store.deleted)
	}
	f.status(t, taskBackupPath, command("disable", on.Revision))
	f.send(t, tasksPath+"/save", sampleTask, 200, nil)
	f.h.davTasks.wg.Wait()
	if after, _ := site.files.Load(file); after != got {
		t.Fatal("disabled upload")
	}
}
