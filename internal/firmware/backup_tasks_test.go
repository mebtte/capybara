package firmware

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/tasks"
)

func taskFixture(t *testing.T, root, base string) (tasks.Task, string, string) {
	t.Helper()
	task := tasks.Task{ID: strings.Repeat("a", 32), Definition: tasks.Definition{
		Name: "网络检查", Interpreter: "sh", Timeout: 1,
		Plans: []tasks.Plan{{Kind: "daily", Enabled: true, Cron: "0 1 * * *"}},
	}}
	header, err := json.Marshal(task.Definition)
	if err != nil {
		t.Fatal(err)
	}
	task.Code = "printf ready"
	script := "# capybara-task-v1 " + string(header) + "\n" + task.Code
	task.Revision = fmt.Sprintf("%x", sha256.Sum256([]byte(script)))
	name := "task-" + task.ID + "-" + task.Revision + ".script"
	if err := os.WriteFile(filepath.Join(root, base, name), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	cron := "0 0 * * * echo keep\n# BEGIN capybara-task-v1 " + task.ID + " " + task.Revision +
		"\n0 1 * * * /usr/bin/capybara run-task scheduled " + task.ID + " " + task.Revision +
		" >/dev/null 2>&1 &\n# END capybara-task-v1 " + task.ID + "\n"
	path := filepath.Join(root, openwrt.RootCrontabPath)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(cron), 0600); err != nil {
		t.Fatal(err)
	}
	return task, name, cron
}

func TestBuildBackupTasks(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		root, db, data := backupFixture(t, legacy)
		task, name, cron := taskFixture(t, root, data)
		history := tasks.History{Dir: filepath.Join(root, data)}
		if err := history.Execute(task, "manual", nil); err != nil {
			t.Fatal(err)
		}
		old := []string{
			data + "/task-" + task.ID + "-" + strings.Repeat("0", 64) + ".script", data + "/task-" + task.ID + ".lock",
			layout.DataLink + "/task-runs.db-journal", layout.Data + "/task-runs.db-shm", data + "/task-runs.db-wal",
			data + "/task-pending.json", data + "/task-cleanup.json", data + "/.capybara-01234",
			"/etc/crontabs/.capybara-cron-123",
		}
		extra := []string{layout.DataLink + "/" + name, data + "/task-runs.db", data + "/task-notes"}
		if !legacy {
			extra = append(extra, openwrt.RootCrontabPath)
		}
		native := nativeBackup(t, "", append(extra, old...)...)
		// 模拟运行中的任务跨越升级. 先前完成的结果保留, 快照中的运行锁归属旧系统.
		var backup string
		stage := t.TempDir()
		err := history.Execute(task, "manual", func(tasks.Run) error {
			var err error
			backup, err = buildBackup(t.Context(), root, stage, native, db.Snapshot)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		headers, files := readBackup(t, backup)
		if string(files[openwrt.RootCrontabPath]) != cron || string(files[data+"/task-notes"]) != "old" ||
			!legacy && files[layout.DataLink+"/"+name] != nil {
			t.Fatal("wrong task contents")
		}
		for _, path := range old {
			if _, ok := headers[path]; ok {
				t.Fatal("restored temporary task state", path)
			}
		}

		// 在新目录中按原路径解包, 用正式任务表解析器和历史库接口核对.
		restored, _, _ := backupFixture(t, legacy)
		for _, path := range []string{openwrt.RootCrontabPath, data + "/" + name, data + "/task-runs.db"} {
			target := filepath.Join(restored, path)
			if headers[path].Mode != 0600 {
				t.Fatal("unsafe mode", path)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, files[path], 0600); err != nil {
				t.Fatal(err)
			}
		}
		scripts, err := openwrt.TaskBackupFiles(restored)
		if err != nil || !slices.Equal(scripts, []string{name}) {
			t.Fatal(scripts, err)
		}
		restoredHistory := tasks.History{Dir: filepath.Join(restored, data)}
		runs, err := restoredHistory.List(task.ID)
		if err != nil || len(runs) != 2 || runs[0].Status != "interrupted" || runs[1].Status != "success" {
			t.Fatal(runs, err)
		}
		if output, err := restoredHistory.Output(task.ID, runs[1].ID); err != nil || output != "ready" {
			t.Fatal(output, err)
		}
	}
}

func TestBuildBackupTasksConflict(t *testing.T) {
	root, db, data := backupFixture(t, false)
	_, name, _ := taskFixture(t, root, data)
	native := nativeBackup(t, "")
	if err := os.WriteFile(filepath.Join(root, data, name), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if file, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot); err == nil || file != "" {
		t.Fatal("accepted unverified script")
	}
}
