package openwrt

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"capybara/internal/tasks"
)

func TestTaskBackupDeletions(t *testing.T) {
	f := newTaskFixture(t)
	ctx := t.Context()
	endpoint := Revision("dav")
	a := f.save(t, tasks.Task{}, testDefinition())
	b := f.save(t, tasks.Task{}, testDefinition())
	drop := func(task tasks.Task, endpoint string) {
		t.Helper()
		change := taskRef(task)
		change.BackupEndpoint = endpoint
		if _, err := f.Change(ctx, change); err != nil {
			t.Fatal(err)
		}
	}
	queue := func(ids ...string) []TaskDeletion {
		t.Helper()
		_, pending, err := f.BackupSnapshot(ctx)
		if err != nil || len(pending) != len(ids) {
			t.Fatal(pending, err)
		}
		for i, id := range ids {
			if pending[i].ID != id || pending[i].Endpoint != endpoint || !pending[i].valid() {
				t.Fatal(pending)
			}
		}
		return pending
	}
	for _, c := range []TaskChange{
		{ID: a.ID, Revision: a.Revision, BackupEndpoint: "invalid"},
		{ID: a.ID, Revision: a.Revision, BackupEndpoint: endpoint, Definition: &a.Definition, Timezone: "UTC"},
		{ID: a.ID, Revision: a.Revision, BackupEndpoint: endpoint, Repair: true},
	} {
		if _, err := f.Change(ctx, c); !errors.Is(err, ErrTaskInvalid) {
			t.Fatal(err)
		}
	}
	drop(a, endpoint)
	first := queue(a.ID)
	path := filepath.Join(f.dir, taskDeletionsFile)
	if st, err := os.Lstat(path); err != nil || st.Mode() != 0600 {
		t.Fatal(st, err)
	}
	drop(b, endpoint)
	queue(a.ID, b.ID)

	// 上传进行期间重新恢复并删除 A, 旧的回执只能确认其创建时看到的操作.
	if err := f.RestoreTask(ctx, a, "UTC"); err != nil {
		t.Fatal(err)
	}
	queue(b.ID)
	drop(a, endpoint)
	second := queue(b.ID, a.ID)
	if second[1].Token == first[0].Token {
		t.Fatal("reused token")
	}
	foreign := second[0]
	foreign.Endpoint = Revision("other")
	if err := f.AcknowledgeDeletions(ctx, append(first, foreign)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(queue(b.ID, a.ID), second) {
		t.Fatal("lost a newer deletion")
	}
	for range 2 {
		if err := f.AcknowledgeDeletions(ctx, second[:1]); err != nil {
			t.Fatal(err)
		}
	}
	queue(a.ID)

	// 关闭备份后恢复又删除同一 ID, 下次启用时保留远程副本.
	if err := f.RestoreTask(ctx, a, "UTC"); err != nil {
		t.Fatal(err)
	}
	drop(a, "")
	queue()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestTaskBackupDeletionRecovery(t *testing.T) {
	for _, phase := range []string{"rollback", "committed", "queued", "retry"} {
		t.Run(phase, func(t *testing.T) {
			f := newTaskFixture(t)
			ctx := t.Context()
			task := f.save(t, tasks.Task{}, testDefinition())
			file, _ := readCronFile(f.path)
			d := TaskDeletion{ID: task.ID, Endpoint: Revision("dav"), Token: taskToken()}
			r := taskRecord{ID: task.ID, Before: task.Revision, Original: Revision(file.body), Deletion: d}
			if err := r.save(f.dir); err != nil {
				t.Fatal(err)
			}
			if phase != "rollback" {
				if err := replaceCronFile(f.path, file, cronFile{exists: true, body: unrelatedCron}); err != nil {
					t.Fatal(err)
				}
			}
			switch phase {
			case "queued":
				if err := os.Rename(filepath.Join(f.dir, taskJournal), filepath.Join(f.dir, taskCleanup)); err != nil {
					t.Fatal(err)
				}
				if err := r.commitDeletions(f.dir); err != nil {
					t.Fatal(err)
				}
			case "retry":
				// 本机删除刚提交时队列临时不可写, 恢复记录应保留到队列写入成功.
				path := filepath.Join(f.dir, taskDeletionsFile)
				if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if _, _, err := f.BackupSnapshot(ctx); !errors.Is(err, ErrTaskPending) {
						t.Fatal(err)
					}
					if _, stage, err := loadTaskRecord(f.dir); err != nil || stage != taskCleanup {
						t.Fatal(stage, err)
					}
				}
				if err := os.Rename(path, path+".bak"); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				list, pending, err := f.BackupSnapshot(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if phase == "rollback" {
					if len(list) != 1 || len(pending) != 0 {
						t.Fatal(list, pending)
					}
				} else if len(list) != 0 || !slices.Equal(pending, []TaskDeletion{d}) {
					t.Fatal(list, pending)
				}
			}
		})
	}
}

func TestTaskBackupQueueProtection(t *testing.T) {
	f := newTaskFixture(t)
	task := f.save(t, tasks.Task{}, testDefinition())
	change := taskRef(task)
	change.BackupEndpoint = Revision("dav")
	path := filepath.Join(f.dir, taskDeletionsFile)
	if err := os.Symlink("other", path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Change(t.Context(), change); !errors.Is(err, ErrCronConflict) {
		t.Fatal(err)
	}
	if e, err := f.readEntry(f.dir, task.ID); err != nil || e.Revision != task.Revision {
		t.Fatal(e, err)
	}
	// 旧版任务事务与新版使用相同的规范序列化.
	record := taskRecord{ID: task.ID, Before: task.Revision, Original: Revision("cron")}
	data, _ := json.Marshal(record)
	want := `{"ID":"` + record.ID + `","Before":"` + record.Before + `","After":"","Original":"` + record.Original + `","Reload":false,"Running":false,"Enabled":false}`
	if string(data) != want {
		t.Fatal(string(data))
	}
}

func TestTaskBackupInterruptedRestore(t *testing.T) {
	for _, committed := range []bool{false, true} {
		f := newTaskFixture(t)
		ctx := t.Context()
		task := f.save(t, tasks.Task{}, testDefinition())
		drop := taskRef(task)
		drop.BackupEndpoint = Revision("dav")
		if _, err := f.Change(ctx, drop); err != nil {
			t.Fatal(err)
		}
		file, _ := readCronFile(f.path)
		record := taskRecord{ID: task.ID, After: task.Revision, Original: Revision(file.body), CancelDeletion: true}
		if err := record.save(f.dir); err != nil {
			t.Fatal(err)
		}
		body, _ := taskScript(task.Definition)
		if err := installManagedFile(scriptPath(f.dir, task.ID, task.Revision), body); err != nil {
			t.Fatal(err)
		}
		if committed {
			if err := replaceCronFile(f.path, file, cronFile{exists: true, body: unrelatedCron + taskBlock(task)}); err != nil {
				t.Fatal(err)
			}
		}
		// 仅在任务表成功切换后撤销离线删除, 回滚至空缺时保留原标识.
		for range 2 {
			list, pending, err := f.BackupSnapshot(ctx)
			if err != nil || (len(list) == 1) != committed || (len(pending) == 1) == committed {
				t.Fatal(committed, list, pending, err)
			}
		}
	}
}
