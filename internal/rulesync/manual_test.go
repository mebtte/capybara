package rulesync

import (
	"strings"
	"testing"

	"capybara/internal/proxy"
	"capybara/internal/tasks"
	"capybara/internal/webdav"
)

func TestManualSyncReview(t *testing.T) {
	dir := newDirectory(t)
	first, a := dir.connect(t)
	second, b := dir.connect(t)
	left, right := first.For(false), second.For(false)
	a.rules = []proxy.SyncRule{record("aa001122", "home.example", "direct")}
	initial := run(t, left, "sync")
	if initial.Enabled || initial.NextAt != 0 || initial.LastAt == 0 {
		t.Fatal(initial)
	}
	run(t, right, "sync")
	a.rules = []proxy.SyncRule{}
	b.rules[0].Mode = "proxy"
	run(t, right, "sync")
	conflict := run(t, left, "sync")
	if conflict.Enabled || len(conflict.Conflicts) != 1 || conflict.LastAt != initial.LastAt {
		t.Fatal(conflict)
	}
	work, err := left.Start(t.Context(), Command{Action: "resolve", Revision: conflict.Revision,
		Choices: map[string]string{conflict.Conflicts[0].ID: "remote"}})
	if err != nil || work == nil || work(t.Context()) != nil || len(a.rules) != 1 || a.rules[0].Mode != "proxy" {
		t.Fatal(a.rules, err)
	}
	delete(dir.files, "proxy-rules.json")
	if s := run(t, left, "sync"); !s.Missing || s.Enabled || len(s.Conflicts) > 0 {
		t.Fatal(s)
	}
	if s := run(t, left, "restore"); s.Missing || s.Enabled || !strings.Contains(dir.files["proxy-rules.json"], "home.example") {
		t.Fatal(s, dir.files)
	}
}

func TestManualBackupPreservesRemote(t *testing.T) {
	ctx := t.Context()
	dir := newDirectory(t)
	m, d := dir.taskRouter(t)
	j := m.Job(webdav.Tasks)
	task := func(name string) tasks.Task {
		return tasks.Task{ID: newRevision(), Revision: newRevision(), Definition: tasks.Definition{
			Name: name, Action: tasks.ActionReboot, Plans: []tasks.Plan{},
		}}
	}
	a, b := task("一"), task("二")
	d.local = []tasks.Task{a, b}
	initial := run(t, j, "sync")
	if initial.Enabled || initial.DeleteRevision != "" || initial.LastAt == 0 || !strings.Contains(dir.files[taskName], a.ID) {
		t.Fatal(initial, dir.files)
	}
	// 手动执行失败保留上次成功时间. 网络恢复后只有再次点击才会上传新内容.
	d.local[0].Name = "已编辑"
	dir.offline = true
	work, err := j.Start(ctx, Command{Action: "sync", Revision: initial.Revision})
	if err != nil || work == nil || work(ctx) == nil {
		t.Fatal("expected offline failure", err)
	}
	if s := status(t, j); s.Error == "" || s.LastAt != initial.LastAt || s.cleanup {
		t.Fatal(s)
	}
	dir.offline = false
	if m.Recover(ctx) != nil || j.Auto(ctx) != nil || strings.Contains(dir.files[taskName], "已编辑") {
		t.Fatal(dir.files)
	}
	if s := run(t, j, "sync"); s.Error != "" || !strings.Contains(dir.files[taskName], "已编辑") {
		t.Fatal(s)
	}
	// 停用前确认的删除留在队列中, 仅手动期间删除的任务保留远端副本.
	on := run(t, j, "enable")
	if err := m.DeleteTask(ctx, a.ID, a.Revision, on.DeleteRevision); err != nil {
		t.Fatal(err)
	}
	run(t, j, "disable")
	if err := m.DeleteTask(ctx, b.ID, b.Revision, ""); err != nil {
		t.Fatal(err)
	}
	run(t, j, "sync")
	if len(d.deleted) != 1 || !strings.Contains(dir.files[taskName], a.ID) || !strings.Contains(dir.files[taskName], b.ID) {
		t.Fatal(d.deleted, dir.files)
	}
	run(t, j, "enable")
	if len(d.deleted) != 0 || strings.Contains(dir.files[taskName], a.ID) || !strings.Contains(dir.files[taskName], b.ID) {
		t.Fatal(d.deleted, dir.files)
	}
}
