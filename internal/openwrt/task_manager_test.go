package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"capybara/internal/layout"
	"capybara/internal/tasks"
)

type taskFixture struct {
	*TaskManager
	service *testCron
	dir     string
}

const unrelatedCron = "# custom\n12 10 * * * /usr/bin/other\n"

func newTaskFixture(t *testing.T) *taskFixture {
	t.Helper()
	s := newTestCron(t)
	root := t.TempDir()
	dir := filepath.Join(root, layout.DataLink)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	probe := s.client.stat
	s.client.stat = func(path string) (os.FileInfo, error) {
		switch path {
		case "/bin/sh", "/bin/ubus":
			return os.Stat("/bin/sh")
		case "/bin/bash", "/usr/bin/python3":
			return nil, os.ErrNotExist
		}
		return probe(path)
	}
	clock := func(context.Context) (time.Time, string, error) { return time.Unix(1800000000, 0).UTC(), "UTC", nil }
	m := &TaskManager{cronManager: s.cronManager, root: root, clock: clock}
	if err := os.WriteFile(m.path, []byte(unrelatedCron), 0600); err != nil {
		t.Fatal(err)
	}
	return &taskFixture{m, s, dir}
}

func testDefinition() tasks.Definition {
	return tasks.Definition{Name: "测试任务", Code: "printf 'hello'; printf ' error' >&2", Interpreter: "sh", Timeout: 10, Plans: []tasks.Plan{}}
}

func (f *taskFixture) save(t *testing.T, prev tasks.Task, d tasks.Definition) tasks.Task {
	t.Helper()
	ctx := t.Context()
	id, err := f.Change(ctx, TaskChange{ID: prev.ID, Revision: prev.Revision, Definition: &d, Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	index, err := f.Index(ctx, id)
	if err != nil || len(index.Tasks) != 1 || index.Tasks[0].Code != d.Code || index.Tasks[0].Timezone != "UTC" {
		t.Fatal(index, err)
	}
	return index.Tasks[0].Task
}

func taskRef(t tasks.Task) TaskChange { return TaskChange{ID: t.ID, Revision: t.Revision} }

func TestTaskLifecycle(t *testing.T) {
	f := newTaskFixture(t)
	ctx := t.Context()
	d := testDefinition()
	first := f.save(t, tasks.Task{}, d)
	if err := f.Dispatch("scheduled", first.ID, first.Revision, io.Discard); !errors.Is(err, ErrTaskChanged) {
		t.Fatal(err)
	}
	var ack bytes.Buffer
	if err := f.Dispatch("manual", first.ID, first.Revision, &ack); err != nil {
		t.Fatal(err)
	}
	var result dispatchResult
	if err := json.Unmarshal(ack.Bytes(), &result); err != nil || result.Run == nil || result.Run.ID != 1 {
		t.Fatal(ack.String(), err)
	}
	runs, err := f.History(ctx, TaskHistoryQuery{ID: first.ID, Limit: tasks.MaxHistoryLimit})
	if err != nil || runs.([]tasks.Run)[0].Status != "success" {
		t.Fatal(runs, err)
	}
	output, err := f.History(ctx, TaskHistoryQuery{ID: first.ID, RunID: 1})
	if err != nil || output.(map[string]string)["output"] != "hello error" {
		t.Fatal(output, err)
	}
	if len(f.service.changes) != 0 {
		t.Fatal(f.service.changes)
	}
	d.Plans = []tasks.Plan{{Kind: "daily", Cron: "0 8 * * *", Enabled: true}, {Kind: "cron", Cron: "0 8 * * 1-5", Enabled: true}, {Kind: "step", Cron: "*/10 * * * *"}}
	updated := f.save(t, first, d)
	if !slices.Equal(f.service.changes, []string{"enable", "start"}) {
		t.Fatal(f.service.changes)
	}
	if err = f.reloadTimezone(ctx); err != nil || f.service.changes[2] != "restart" {
		t.Fatal(f.service.changes, err)
	}
	if _, err = os.Stat(scriptPath(f.dir, first.ID, first.Revision)); !os.IsNotExist(err) {
		t.Fatal("old version retained")
	}
	file, _ := readCronFile(f.path)
	if !strings.HasPrefix(file.body, unrelatedCron) || strings.Contains(file.body, "hello") || strings.Count(file.body, taskCommand) != 2 {
		t.Fatal(file.body)
	}
	index, err := f.Index(ctx, "")
	if err != nil || len(index.Tasks) != 1 || index.Tasks[0].Code != "" || index.Tasks[0].Last == nil || len(index.Tasks[0].Next) != 3 {
		t.Fatal(index, err)
	}
	// 面板尚未启动时, cron 执行器只依赖真实脚本和计划.
	standalone := *f.TaskManager
	standalone.client = nil
	if err = standalone.Dispatch("scheduled", updated.ID, updated.Revision, io.Discard); err != nil {
		t.Fatal(err)
	}
	h := tasks.History{Dir: f.dir}
	all, err := h.List("")
	if err != nil || len(all) != 2 || all[0].Trigger != "scheduled" {
		t.Fatal(all, err)
	}
	page, err := f.History(ctx, TaskHistoryQuery{ID: first.ID, Before: all[0].ID, Limit: 1})
	if err != nil || len(page.([]tasks.Run)) != 1 || page.([]tasks.Run)[0].ID != result.Run.ID {
		t.Fatal(page, err)
	}
	f.service.running = false
	index, err = f.Index(ctx, "")
	if err != nil || index.CronIssue != "stopped" {
		t.Fatal(index, err)
	}
	repair := taskRef(updated)
	repair.Repair = true
	if _, err = f.Change(ctx, repair); err != nil || !f.service.running {
		t.Fatal(err)
	}
	d.Plans[0].Enabled = false
	d.Plans[1].Enabled = false
	disabled := f.save(t, updated, d)
	file, _ = readCronFile(f.path)
	if strings.Contains(file.body, taskCommand) || !f.service.enabled || !f.service.running {
		t.Fatal(file.body)
	}
	if _, err = f.Change(ctx, taskRef(disabled)); err != nil {
		t.Fatal(err)
	}
	all, err = h.List("")
	file, _ = readCronFile(f.path)
	if err != nil || len(all) != 0 || file.body != unrelatedCron {
		t.Fatal(all, err, file.body)
	}
}

func TestTaskEditsAndConflicts(t *testing.T) {
	f := newTaskFixture(t)
	ctx := t.Context()
	d := testDefinition()
	a := f.save(t, tasks.Task{}, d)
	d.Name = "任务 B"
	b := f.save(t, tasks.Task{}, d)
	d.Code = "printf updated"
	newA := f.save(t, a, d)
	for _, action := range []TaskChange{taskRef(a), {ID: a.ID, Revision: a.Revision, Definition: &d, Timezone: "UTC"}, {ID: b.ID, Revision: b.Revision, Definition: &d, Timezone: "Asia/Shanghai"}} {
		if _, err := f.Change(ctx, action); !errors.Is(err, ErrTaskChanged) {
			t.Fatal(err)
		}
	}
	if err := f.Dispatch("manual", a.ID, a.Revision, io.Discard); !errors.Is(err, ErrTaskChanged) {
		t.Fatal(err)
	}
	d.Code = "printf again"
	f.save(t, newA, d)
	// 无关任务变化允许旧页面提交, 修改过的受管段需保留现场.
	b = f.save(t, b, d)
	file, _ := readCronFile(f.path)
	conflict := strings.Replace(file.body, taskEnd+b.ID, "1 0 * * * /bin/other\n"+taskEnd+b.ID, 1)
	if err := os.WriteFile(f.path, []byte(conflict), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Change(ctx, taskRef(b)); !errors.Is(err, ErrCronConflict) {
		t.Fatal(err)
	}
	if after, _ := readCronFile(f.path); after.body != conflict {
		t.Fatal(after.body)
	}
}

func TestTaskRollbackAndMissingCron(t *testing.T) {
	f := newTaskFixture(t)
	d := testDefinition()
	before := f.save(t, tasks.Task{}, d)
	d.Plans = []tasks.Plan{{Kind: "daily", Cron: "0 2 * * *", Enabled: true}}
	f.service.missing = true
	update := taskRef(before)
	update.Timezone, update.Definition = "UTC", &d
	if _, err := f.Change(t.Context(), update); !errors.Is(err, ErrCronMissing) {
		t.Fatal(err)
	}
	f.service.missing = false
	f.service.fail = func(action string) bool { return action == "start" }
	if _, err := f.Change(t.Context(), update); !errors.Is(err, ErrCronStopped) {
		t.Fatal(err)
	}
	got, err := f.Index(t.Context(), before.ID)
	if err != nil || got.Tasks[0].Revision != before.Revision || f.service.enabled {
		t.Fatal(got, err)
	}
	if _, phase, err := loadTaskRecord(f.dir); err != nil || phase != "" {
		t.Fatal(phase, err)
	}
}
