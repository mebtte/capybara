package openwrt

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/tasks"
)

func TestTaskInterruptedCommit(t *testing.T) {
	for _, phase := range []string{"intent", "script", "published", "cleanup", "conflict", "rollback", "changed"} {
		t.Run(phase, func(t *testing.T) {
			f := newTaskFixture(t)
			ctx := t.Context()
			d := testDefinition()
			old := f.save(t, tasks.Task{}, d)
			d.Plans = []tasks.Plan{{Kind: "daily", Cron: "0 1 * * *", Enabled: true}}
			script, rev := taskScript(d)
			next := tasks.Task{ID: old.ID, Revision: rev, Definition: d}
			file, _ := readCronFile(f.path)
			record := taskRecord{ID: old.ID, Before: old.Revision, After: rev, Original: Revision(file.body), Reload: true}
			if err := record.save(f.dir); err != nil {
				t.Fatal(err)
			}
			path := scriptPath(f.dir, next.ID, rev)
			if phase != "intent" {
				if err := installManagedFile(path, script); err != nil {
					t.Fatal(err)
				}
			}
			committed := phase == "published" || phase == "cleanup" || phase == "conflict"
			want := old.Revision
			if committed {
				want = rev
				after := cronFile{body: unrelatedCron + taskBlock(next), exists: true}
				if err := replaceCronFile(f.path, file, after); err != nil {
					t.Fatal(err)
				}
			}
			switch phase {
			case "rollback", "changed":
				f.service.enabled = true
				if phase == "changed" {
					if err := os.WriteFile(f.path, []byte(file.body+"# Admin\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "published":
				f.service.fail = func(action string) bool { return action == "start" }
				for range 2 {
					if err := f.Recover(ctx); !errors.Is(err, ErrCronStopped) {
						t.Fatal(err)
					}
					if _, err := os.Stat(scriptPath(f.dir, old.ID, old.Revision)); err != nil {
						t.Fatal("lost old script during retry", err)
					}
				}
				f.service.fail = nil
			case "cleanup":
				if err := os.Rename(filepath.Join(f.dir, taskJournal), filepath.Join(f.dir, taskCleanup)); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(scriptPath(f.dir, old.ID, old.Revision)); err != nil {
					t.Fatal(err)
				}
			case "conflict":
				if err := os.WriteFile(path, []byte(script+"# changed"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := f.Recover(ctx); !errors.Is(err, ErrCronConflict) {
					t.Fatal(err)
				}
				if got, _ := os.ReadFile(path); string(got) != script+"# changed" {
					t.Fatal("modified administrator file")
				}
				if err := os.WriteFile(path, []byte(script), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := f.Recover(ctx); err != nil {
					t.Fatal(err)
				}
			}
			entry, err := f.readEntry(f.dir, old.ID)
			if err != nil || entry.Revision != want {
				t.Fatal(entry, err)
			}
			if _, marker, err := loadTaskRecord(f.dir); err != nil || marker != "" {
				t.Fatal(marker, err)
			}
			if (phase == "rollback" || phase == "cleanup") && f.service.enabled || phase == "changed" && !f.service.enabled {
				t.Fatal(f.service.changes)
			}
			if phase == "published" && !f.service.running {
				t.Fatal("failed to enable cron")
			}
			if !committed {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestTaskInterruptedDeletion(t *testing.T) {
	f := newTaskFixture(t)
	d := testDefinition()
	d.Plans = []tasks.Plan{{Kind: "daily", Cron: "0 1 * * *", Enabled: true}}
	old := f.save(t, tasks.Task{}, d)
	if err := f.Dispatch("manual", old.ID, old.Revision, io.Discard); err != nil {
		t.Fatal(err)
	}
	file, _ := readCronFile(f.path)
	r := taskRecord{ID: old.ID, Before: old.Revision, Original: Revision(file.body), Reload: true, Running: true, Enabled: true}
	if err := r.save(f.dir); err != nil {
		t.Fatal(err)
	}
	if err := replaceCronFile(f.path, file, cronFile{body: unrelatedCron, exists: true}); err != nil {
		t.Fatal(err)
	}
	f.service.running = false
	if err := f.Recover(t.Context()); err != nil || !f.service.running {
		t.Fatal(err, f.service.changes)
	}
	h := tasks.History{Dir: f.dir}
	runs, err := h.List("")
	if err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
}

func TestTaskManagedFiles(t *testing.T) {
	f := newTaskFixture(t)
	d := testDefinition()
	saved := f.save(t, tasks.Task{}, d)
	body := taskBlock(saved)
	for _, invalid := range []string{body + body, strings.Replace(body, taskEnd, "", 1), taskCommand + saved.ID + "\n" + body, "# BEGIN capybara-task-v2 x\n"} {
		if _, err := taskEntries(f.dir, invalid, ""); !errors.Is(err, ErrCronConflict) {
			t.Fatal("accepted", invalid, err)
		}
	}
	name := scriptPath(f.dir, saved.ID, saved.Revision)
	if err := os.Rename(name, name+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(name+".bak", name); err != nil {
		t.Fatal(err)
	}
	if err := f.Dispatch("manual", saved.ID, saved.Revision, io.Discard); err == nil {
		t.Fatal("ran a linked script")
	}
}
