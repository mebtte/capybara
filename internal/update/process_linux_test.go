package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 交接时原程序也是测试二进制. 仅在隔离的子进程中模拟其只读版本命令.
func TestMain(m *testing.M) {
	if os.Getenv("CAPYBARA_TEST_HANDOFF") != "" && len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println("0.0.7")
		return
	}
	m.Run()
}

// 用两份测试程序代替新旧服务, 实际执行内核进程切换和失败回退, 所有文件均位于测试目录.
func TestProcessHandoff(t *testing.T) {
	if dir := os.Getenv("CAPYBARA_TEST_HANDOFF"); dir != "" {
		testHandoffProcess(t, dir)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"success", "rollback", "before-exec", "before-activate", "linked-success", "linked-rollback"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "capybara")
			staged := filepath.Join(dir, downloadPrefix+"12345")
			for _, path := range []string{target, staged} {
				if err := os.WriteFile(path, program, 0755); err != nil {
					t.Fatal(err)
				}
				// 跟随 stage 显式设置最终权限, 覆盖运行测试时的 umask.
				if err := os.Chmod(path, 0755); err != nil {
					t.Fatal(err)
				}
			}
			entry := target
			if action, linked := strings.CutPrefix(mode, "linked-"); linked {
				mode = action
				entry = filepath.Join(t.TempDir(), "capybara")
				if err := os.Symlink(target, entry); err != nil {
					t.Fatal(err)
				}
			}
			old, _ := os.Stat(target)
			oldEntry, _ := os.Lstat(entry)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, entry, "-test.run=^TestProcessHandoff$")
			cmd.Env = append(os.Environ(), "CAPYBARA_TEST_HANDOFF="+dir, "CAPYBARA_TEST_MODE="+mode, "CAPYBARA_TEST_ENTRY="+entry)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("handoff: %v %s", err, out)
			}
			current, err := os.Stat(target)
			if err != nil || os.SameFile(current, old) != (mode != "success") {
				t.Fatal("wrong executable after handoff")
			}
			if entry != target {
				if after, err := os.Lstat(entry); err != nil || !os.SameFile(after, oldEntry) || installationPath(entry, target) != target {
					t.Fatal("entry link changed during handoff", err)
				}
			}
			db := filepath.Join(dir, "state")
			if mode == "before-exec" || mode == "before-activate" {
				checkTrialFile(t, db, "rollback")
				r := scanRecovery(t, db, target, false, false)
				if !errors.Is(r.Finish(nil), ErrCleanupConflict) || absent(staged) || absent(staged+".old") {
					t.Fatal("lost replacement after interrupted handoff")
				}
				return
			}
			if _, err := os.Stat(staged); !os.IsNotExist(err) {
				t.Fatal("staged executable retained")
			}
			checkTrialFile(t, db, mode)
		})
	}
}

func testHandoffProcess(t *testing.T, dir string) {
	target := filepath.Join(dir, "capybara")
	database := filepath.Join(dir, "state")
	entry := os.Getenv("CAPYBARA_TEST_ENTRY")
	tx, err := beginTrial(database, entry, target)
	if err != nil {
		t.Fatal(err)
	}
	mode := os.Getenv("CAPYBARA_TEST_MODE")
	if WasRolledBack() {
		if !running(target) {
			t.Fatal("failed to return to installed program")
		}
		checkTrialFile(t, database, "rollback")
		return
	}
	if tx == nil {
		if !running(target) {
			t.Fatal("unexpected executable")
		}
		if err := os.Setenv("CAPYBARA_TEST_PID", strconv.Itoa(os.Getpid())); err != nil {
			t.Fatal(err)
		}
		trialFile(t, database, "rollback")
		tx = trial(filepath.Join(dir, downloadPrefix+"12345"), target, database)
		tx.entry = entry
		registerUpdate(t, database, tx)
		err := tx.launch(t.Context(), func(_ context.Context, snapshot *os.File) error {
			if mode == "before-exec" {
				changeUpdateFile(t, tx.executable, true)
			}
			_, err := snapshot.WriteString("older snapshot")
			return err
		})
		if mode == "before-exec" && errors.Is(err, ErrVerification) {
			return
		}
		t.Fatal(err)
	}
	if os.Getenv("CAPYBARA_TEST_PID") != strconv.Itoa(os.Getpid()) || running(target) {
		t.Fatal("invalid trial process")
	}
	if mode == "before-activate" {
		changeUpdateFile(t, tx.executable, true)
		if !errors.Is(tx.Activate(), ErrVerification) {
			t.Fatal("accepted replacement during trial")
		}
		t.Fatal(tx.Rollback())
	}
	if mode == "rollback" {
		// 模拟早期更新器直接交接到超出兼容范围的程序. 由候选版本拒绝并回退.
		if err := tx.CheckUpgrade(t.Context(), "1.0.0", "0.0.8"); !errors.Is(err, ErrIncompatible) {
			t.Fatal("unexpected compatibility result", err)
		}
		t.Fatal(tx.Rollback())
	}
	if err := tx.CheckUpgrade(t.Context(), "1.0.0", "0.0.8,0.0.7"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Activate(); err != nil || !running(target) {
		t.Fatal("failed to activate installed executable", err)
	}
	trialFile(t, database, "success")
	if err := tx.cleanup(); err != nil {
		t.Fatal(err)
	}
}
