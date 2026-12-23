package openwrt

import (
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/tasks"
)

func TestTaskBackupAndRestore(t *testing.T) {
	ctx := t.Context()
	source := newTaskFixture(t)
	d := testDefinition()
	d.Plans = []tasks.Plan{{Kind: "daily", Cron: "0 4 * * *", Enabled: true}, {Kind: "hour", Cron: "0 * * * *"}}
	script := source.save(t, tasks.Task{}, d)
	reboot := source.save(t, tasks.Task{}, tasks.Definition{Name: d.Name, Action: tasks.ActionReboot, Plans: d.Plans})
	all, deleted, err := source.BackupSnapshot(ctx)
	if err != nil || len(deleted) != 0 || !reflect.DeepEqual(all, []tasks.Task{script, reboot}) {
		t.Fatal(all, deleted, err)
	}

	target := newTaskFixture(t)
	for _, remote := range all {
		if err := target.RestoreTask(ctx, remote, "UTC"); err != nil {
			t.Fatal(err)
		}
		if !remote.Plans[0].Enabled {
			t.Fatal("modified source")
		}
		if err := target.RestoreTask(ctx, remote, "UTC"); !errors.Is(err, ErrTaskChanged) {
			t.Fatal("overwrote existing task", err)
		}
	}
	restored, _, err := target.BackupSnapshot(ctx)
	if err != nil || len(restored) != len(all) {
		t.Fatal(restored, err)
	}
	for i, item := range restored {
		want := all[i]
		want.Plans[0].Enabled = false
		_, want.Revision = taskScript(want.Definition)
		if !reflect.DeepEqual(item, want) {
			t.Fatal(item, want)
		}
		if err := target.Dispatch("scheduled", item.ID, item.Revision, io.Discard); !errors.Is(err, ErrTaskChanged) {
			t.Fatal("scheduled a restored task", err)
		}
	}
	file, err := readCronFile(target.path)
	if err != nil || !strings.HasPrefix(file.body, unrelatedCron) || strings.Contains(file.body, taskCommand) || len(target.service.changes) != 0 {
		t.Fatal(file, target.service.changes, err)
	}
}

func TestTaskRestoreChecks(t *testing.T) {
	f := newTaskFixture(t)
	ctx := t.Context()
	item := tasks.Task{ID: Revision("restored"), Definition: testDefinition()}
	if err := f.RestoreTask(ctx, item, "Asia/Shanghai"); !errors.Is(err, ErrTaskChanged) {
		t.Fatal("timezone changed", err)
	}
	if _, err := f.Change(ctx, TaskChange{ID: item.ID, Definition: &item.Definition, Timezone: "UTC"}); !errors.Is(err, ErrTaskInvalid) {
		t.Fatal("ordinary save accepted a caller-selected id", err)
	}
	for _, tc := range []struct {
		edit func(*tasks.Task)
		want error
	}{
		{func(t *tasks.Task) { t.ID = "../untrusted" }, ErrTaskInvalid},
		{func(t *tasks.Task) { t.Interpreter = "python3" }, ErrCronMissing},
		{func(t *tasks.Task) { t.Action = "reboot" }, ErrTaskInvalid},
		{func(t *tasks.Task) {
			t.Definition = tasks.Definition{Name: "未知", Action: "other", Plans: []tasks.Plan{}}
		}, ErrTaskInvalid},
		{func(t *tasks.Task) { t.Plans = []tasks.Plan{{Kind: "cron", Cron: "0 4 * * * x"}} }, ErrTaskInvalid},
	} {
		bad := item
		tc.edit(&bad)
		if err := f.RestoreTask(ctx, bad, "UTC"); !errors.Is(err, tc.want) {
			t.Fatal(bad, err)
		}
	}
	// 同一 ID 同时确认时仅首次创建成功, 同名的其它任务保持原样.
	other := f.save(t, tasks.Task{}, testDefinition())
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- f.RestoreTask(ctx, item, "UTC") }()
	}
	if a, b := <-done, <-done; !(a == nil && errors.Is(b, ErrTaskChanged) || b == nil && errors.Is(a, ErrTaskChanged)) {
		t.Fatal(a, b)
	}
	list, _, err := f.BackupSnapshot(ctx)
	if err != nil || len(list) != 2 || !reflect.DeepEqual(list[0], other) || list[1].ID != item.ID {
		t.Fatal(list, err)
	}
}

func TestTaskBackupSnapshotLimit(t *testing.T) {
	f := newTaskFixture(t)
	d := testDefinition()
	d.Code = strings.Repeat("x", 64<<10)
	body, revision := taskScript(d)
	var cron strings.Builder
	for i := range 65 {
		id := Revision(i)
		if err := os.WriteFile(scriptPath(f.dir, id, revision), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		cron.WriteString(taskBlock(tasks.Task{ID: id, Revision: revision, Definition: d}))
	}
	if err := os.WriteFile(f.path, []byte(cron.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if list, _, err := f.BackupSnapshot(t.Context()); list != nil || !errors.Is(err, ErrTaskBackupSize) {
		t.Fatal(len(list), err)
	}
}
