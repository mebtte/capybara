package openwrt

import (
	"errors"
	"os"
	"slices"
	"testing"

	"capybara/internal/store"
	"capybara/internal/tasks"
)

func TestTaskActionEdits(t *testing.T) {
	f := newTaskFixture(t)
	ctx := t.Context()
	d := tasks.Definition{Action: tasks.ActionReboot, Name: "重启", Plans: []tasks.Plan{
		{Kind: "week", Enabled: true, Cron: "0 4 * * 6,0"},
		{Kind: "cron", Enabled: false, Cron: "20 5 * * 1-5"},
	}}
	old := f.save(t, tasks.Task{}, d)
	script := f.save(t, tasks.Task{}, testDefinition())

	// 已有任务只能编辑本类型的配置. 两个方向都验证, 保留原来的执行内容和计划.
	for _, pair := range [][2]tasks.Task{{old, script}, {script, old}} {
		c := taskRef(pair[0])
		c.Timezone, c.Definition = "UTC", &pair[1].Definition
		if _, err := f.Change(ctx, c); !errors.Is(err, ErrTaskInvalid) {
			t.Fatal("changed task type", err)
		}
	}
	d.Plans[1].Enabled = true
	current := f.save(t, old, d)
	if !slices.Equal(current.Plans, d.Plans) || current.Action != tasks.ActionReboot {
		t.Fatal(current)
	}
	d.Name = "周末重启"
	stale := taskRef(old)
	stale.Timezone, stale.Definition = "UTC", &d
	if _, err := f.Change(ctx, stale); !errors.Is(err, ErrTaskChanged) {
		t.Fatal("stale save", err)
	}
	if _, err := f.Change(ctx, taskRef(old)); !errors.Is(err, ErrTaskChanged) {
		t.Fatal("stale delete", err)
	}
	f.save(t, current, d)
}

func TestTaskActionDependency(t *testing.T) {
	f := newTaskFixture(t)
	ctx := t.Context()
	plan := store.DefaultRebootPlan()
	plan.Enabled = true
	original := unrelatedCron + cronBlock(plan)
	if err := os.WriteFile(f.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	stat := f.client.stat
	missing := true
	f.client.stat = func(path string) (os.FileInfo, error) {
		if missing && path == "/bin/ubus" {
			return nil, os.ErrNotExist
		}
		return stat(path)
	}
	if err := f.MigrateReboot(ctx); !errors.Is(err, ErrCronMissing) {
		t.Fatal(err)
	}
	if file, err := readCronFile(f.path); err != nil || file.body != original {
		t.Fatal(file, err)
	}
	missing = false
	if err := f.MigrateReboot(ctx); err != nil {
		t.Fatal(err)
	}

	// 运行环境变化时独立标记预设, 管理员仍可创建脚本和停用或删除重启计划.
	missing = true
	script := f.save(t, tasks.Task{}, testDefinition())
	index, err := f.Index(ctx, "")
	if err != nil || len(index.Tasks) != 2 || !index.Tasks[0].MissingAction || index.Tasks[1].MissingAction || index.Tasks[1].ID != script.ID {
		t.Fatal(index, err)
	}
	action := index.Tasks[0].Task
	info, err := f.Index(ctx, action.ID)
	if err != nil || len(info.Tasks) != 1 || !info.Tasks[0].MissingAction {
		t.Fatal(info, err)
	}
	c := taskRef(action)
	c.Repair = true
	if _, err = f.Change(ctx, c); !errors.Is(err, ErrCronMissing) {
		t.Fatal(err)
	}
	action.Plans[0].Enabled = false
	paused := f.save(t, action, action.Definition)
	if _, err = f.Change(ctx, taskRef(paused)); err != nil {
		t.Fatal(err)
	}
}
