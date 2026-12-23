package rulesync

import (
	"errors"
	"strings"
	"testing"

	"capybara/internal/webdav"
)

func TestTaskBackupInvalidDocument(t *testing.T) {
	dir := newDirectory(t)
	m, d := dir.taskRouter(t)
	job := m.Job(webdav.Tasks)
	run(t, job, "enable")
	for _, bad := range []string{
		`{"version":2,"tasks":[]}`, `{"version":1,"tasks":null}`, `{"version":1,"tasks":[],"tasks":[]}`,
		`{"version":1,"tasks":[],"extra":1}`, taskFile(remoteScript, remoteScript), taskFile(remoteScript) + "{}",
		taskFile(strings.Replace(remoteScript, `"name":`, `"id":"id","name":`, 1)),
		taskFile(strings.Replace(remoteScript, "aaaaaaaa", "../file/", 1)),
		taskFile(strings.Replace(remoteScript, "df -h /", strings.Repeat("x", 65537), 1)),
		taskFile(strings.Replace(remoteScript, "df -h /", string([]byte{0xff}), 1)),
		taskFile(strings.Replace(remoteScript, "df -h /", `\u0000`, 1)),
		taskFile(strings.Replace(remoteScript, `"sh"`, `"/bin/sh"`, 1)),
		taskFile(strings.Replace(remoteScript, `"timeout":10`, `"timeout":null`, 1)),
		taskFile(strings.Replace(remoteReboot, `"action":`, `"code":"","action":`, 1)),
		taskFile(strings.Replace(remoteReboot, `"action":`, `"interpreter":"sh","action":`, 1)),
		taskFile(strings.Replace(remoteReboot, `"reboot"`, `null`, 1)),
		taskFile(strings.Replace(remoteReboot, `"cron":`, `"enabled":true,"cron":`, 1)),
		taskFile(strings.Replace(remoteReboot, `"cron":`, `"kind":"cron","cron":`, 1)),
		taskFile(strings.Replace(remoteReboot, "0 4 * * *", "0 4 * * * command", 1)),
	} {
		dir.files[taskName] = bad
		if err := job.Auto(t.Context()); !errors.Is(err, errTaskFormat) {
			t.Fatalf("backup accepted %.80q: %v", bad, err)
		}
		if _, err := m.RemoteTasks(t.Context()); !errors.Is(err, errTaskFormat) {
			t.Fatalf("preview accepted %.80q: %v", bad, err)
		}
		if dir.files[taskName] != bad || len(d.local) != 0 {
			t.Fatal("invalid file changed local or remote data")
		}
	}
}

func TestTaskBackupRecoveryDisabled(t *testing.T) {
	for _, method := range []webdav.LockMethod{webdav.LockMove, webdav.LockCopy} {
		t.Run(string(method), func(t *testing.T) { testTaskBackupRecoveryDisabled(t, method) })
	}
}

func testTaskBackupRecoveryDisabled(t *testing.T, method webdav.LockMethod) {
	ctx := t.Context()
	dir := newDirectory(t)
	m, _ := dir.taskRouter(t)
	job := m.Job(webdav.Tasks)
	dir.lockMethod = method
	dir.failUnlock = true
	work, err := job.Start(ctx, Command{Action: "enable", Revision: status(t, job).Revision})
	if err != nil || work(ctx) == nil {
		t.Fatal("expected lock cleanup failure", err)
	}
	lock := "capybara-lock-tasks.json"
	if dir.files[lock] == "" {
		t.Fatal("missing task write lock")
	}
	dir.offline = true
	disable, err := job.Start(ctx, Command{Action: "disable", Revision: status(t, job).Revision})
	if err != nil || disable == nil || disable(ctx) == nil || job.Enabled() {
		t.Fatal("expected cleanup while disabled", err)
	}
	dir.offline, dir.failUnlock = false, false
	dir.files[taskName] = taskFile(remoteScript)
	if err := m.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if dir.files[lock] != "" || dir.files[taskName] != taskFile(remoteScript) {
		t.Fatal(dir.files)
	}
	if s, _, err := job.inspect(ctx); err != nil || s.cleanup || s.Enabled {
		t.Fatal(s, err)
	}
}
