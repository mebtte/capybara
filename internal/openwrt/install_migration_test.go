package openwrt

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/rebootlock"
)

// 用打开的旧程序模拟 /proc/self/exe. 迁移期间只允许查询 procd 的当前实例.
func legacyService(t *testing.T) (*testInstaller, *os.File) {
	t.Helper()
	s := newTestInstaller(t)
	if err := os.Rename(s.source, s.program); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.init, []byte(testInit), 0755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(s.root, layout.DataLink)
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "capybara.db"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(s.program)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { source.Close() })
	s.run = func(cmd *exec.Cmd) error {
		if cmd.Path != "/bin/ubus" || cmd.Args[3] != "list" {
			t.Fatal("unexpected service change", cmd.Args)
		}
		_, err := fmt.Fprintf(cmd.Stdout, `{"capybara":{"instances":{"instance1":{"command":["/usr/bin/capybara"],"pid":%d}}}}`, os.Getpid())
		return err
	}
	return s, source
}

func TestMigrateRunningService(t *testing.T) {
	for _, stage := range []string{"enabled", "disabled", "program", "data", "init"} {
		t.Run(stage, func(t *testing.T) {
			s, source := legacyService(t)
			enabled := stage != "disabled"
			if enabled {
				for _, name := range bootNames {
					if err := os.Symlink("../init.d/capybara", filepath.Join(s.root, "etc/rc.d", name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			links := []struct{ entry, target string }{
				{s.program, filepath.Join(s.root, layout.Program)},
				{filepath.Join(s.root, layout.DataLink), filepath.Join(s.root, layout.Data)},
				{s.init, filepath.Join(s.root, layout.Script)},
			}
			before := make([]os.FileInfo, len(links))
			for n, link := range links {
				before[n], _ = os.Lstat(link.entry)
			}
			// 模拟每次原子交换前中断. 之前的步骤已经完成, 当前目标留下自指链接.
			if stop, ok := map[string]int{"program": 0, "data": 1, "init": 2}[stage]; ok {
				if err := s.directories(true); err != nil {
					t.Fatal(err)
				}
				for n, link := range links[:stop] {
					if err := layout.Migrate(link.entry, link.target, before[n]); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(links[stop].target, links[stop].target); err != nil {
					t.Fatal(err)
				}
			}
			lock, err := rebootlock.Exclusive(filepath.Join(s.root, "/var/run/capybara-update.lock"))
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			for range 2 {
				if err := s.migrate(t.Context(), source, testInit); err != nil {
					t.Fatal(err)
				}
				for n, link := range links {
					after, err := os.Lstat(link.target)
					if err != nil || !layout.TrustedLink(link.entry, link.target) || !os.SameFile(before[n], after) {
						t.Fatal("changed file", link, err)
					}
				}
				count, err := s.bootLinks()
				if err != nil || enabled && count != len(bootNames) || !enabled && count != 0 {
					t.Fatal("boot state changed", count, err)
				}
			}
		})
	}
}

func TestMigrateServiceGuards(t *testing.T) {
	for name, issue := range map[string]MigrationIssue{
		"script":     {Reason: "migration_script_content", Path: layout.Init},
		"mode":       {Reason: "migration_script", Path: layout.Init},
		"image":      {Reason: "migration_program", Path: layout.Bin},
		"occupied":   {Reason: "migration_occupied", Path: layout.Program},
		"directory":  {Reason: "migration_directory", Path: "/opt"},
		"boot":       {Reason: "migration_boot", Path: "/etc/rc.d/S95capybara"},
		"hook":       {Reason: "migration_hooks", Path: AccessTablePath},
		"data":       {Reason: "migration_occupied", Path: layout.Data},
		"dataMode":   {Reason: "migration_data", Path: layout.DataLink},
		"update":     {Reason: "migration_update", Path: layout.DataLink},
		"uninstall":  {Reason: "migration_uninstall", Path: "/etc/init.d/.capybara-uninstall.pending"},
		"custom":     {Reason: "migration_procd"},
		"removed":    {},
		"standalone": {},
		"busy":       {},
	} {
		t.Run(name, func(t *testing.T) {
			s, source := legacyService(t)
			var err error
			want := ErrMigrationConflict
			switch name {
			case "script":
				err = os.WriteFile(s.init, []byte("custom"), 0755)
			case "mode":
				err = os.Chmod(s.init, 0700)
			case "directory":
				err = os.Symlink("/custom", filepath.Join(s.root, "/opt"))
			case "boot":
				err = os.Symlink("/custom", filepath.Join(s.root, "/etc/rc.d/S95capybara"))
			case "occupied":
				if err := s.directories(true); err != nil {
					t.Fatal(err)
				}
				err = os.WriteFile(filepath.Join(s.root, layout.Program), []byte("other"), 0755)
			case "hook":
				err = os.WriteFile(filepath.Join(s.root, AccessTablePath), []byte("custom"), 0600)
			case "uninstall":
				err = os.WriteFile(s.script(testInit).pendingEntry(), []byte(testInit), 0755)
			case "image":
				if err := os.Rename(s.program, s.source); err != nil {
					t.Fatal(err)
				}
				err = os.WriteFile(s.program, []byte(testProgram), 0755)
			case "data":
				err = os.MkdirAll(filepath.Join(s.root, layout.Data), 0700)
			case "dataMode":
				err = os.Chmod(filepath.Join(s.root, layout.DataLink), 0755)
			case "update":
				err = os.WriteFile(filepath.Join(s.root, layout.DataLink, "capybara.db.capybara-update-v2-42.owner"), []byte("pending"), 0600)
			case "removed":
				err = os.Rename(s.init, s.script(testInit).pendingEntry())
				want = nil
			case "standalone":
				s.run = func(cmd *exec.Cmd) error {
					_, err := fmt.Fprint(cmd.Stdout, `{"capybara":{"instances":{"other":{"command":["/usr/bin/capybara"],"pid":9999999}}}}`)
					return err
				}
				want = nil
			case "custom":
				s.run = func(cmd *exec.Cmd) error {
					_, err := fmt.Fprint(cmd.Stdout, `{"capybara":{"instances":{"other":{"command":["/usr/bin/custom"]}}}}`)
					return err
				}
			case "busy":
				unlock, err := s.lock()
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
				want = rebootlock.ErrBusy
			}
			if err != nil {
				t.Fatal(err)
			}
			err = s.migrate(t.Context(), source, testInit)
			if !errors.Is(err, want) {
				t.Fatal("unexpected result", err)
			}
			if got := MigrationProblem(err); issue.Reason == "" && got != nil || issue.Reason != "" && (got == nil || *got != issue) {
				t.Fatal("unexpected migration issue", got, err)
			}
			if info, err := os.Lstat(s.program); err != nil || !info.Mode().IsRegular() {
				t.Fatal("moved program", err)
			}
			if info, err := os.Lstat(filepath.Join(s.root, layout.DataLink)); err != nil || !info.IsDir() {
				t.Fatal("moved data", err)
			}
			if name == "removed" {
				if _, err := os.Lstat(s.init); !os.IsNotExist(err) {
					t.Fatal("restored service during uninstall")
				}
			}
		})
	}
	if err := migrationError(fmt.Errorf("sync: %w", syscall.ENOSPC)); !errors.Is(err, syscall.ENOSPC) || errors.Is(err, ErrMigrationConflict) {
		t.Fatal("temporary failure should retry", err)
	}
}

// 模拟已经完成主程序迁移的设备. 某个独立目录冲突时, 其它目录先行迁移,
// 管理员核对冲突并重新检查后继续剩余步骤.
func TestServiceDirectoryRetry(t *testing.T) {
	s, source := legacyService(t)
	if err := s.migrate(t.Context(), source, testInit); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{layout.LegacyDoH, layout.LegacyDNS, layout.LegacyProxy, layout.Proxy} {
		dir := filepath.Join(s.root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		err := s.migrate(t.Context(), source, testInit)
		if issue := MigrationProblem(err); issue == nil || issue.Reason != "migration_occupied" || issue.Path != layout.Proxy {
			t.Fatal(issue, err)
		}
		for _, name := range []string{layout.DoH, layout.DNS} {
			if !layout.TrustedLink(filepath.Join(s.root, layout.LegacyService(name)), filepath.Join(s.root, name)) {
				t.Fatal("unrelated service skipped", name)
			}
		}
		for _, name := range []string{layout.LegacyProxy, layout.Proxy} {
			if value, err := os.ReadFile(filepath.Join(s.root, name, "config.json")); err != nil || string(value) != name {
				t.Fatal("conflicting config changed", err)
			}
		}
	}
	target := filepath.Join(s.root, layout.Proxy)
	if err := os.Rename(target, target+".saved"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.migrate(t.Context(), source, testInit); err != nil {
			t.Fatal(err)
		}
		if value, err := os.ReadFile(filepath.Join(target, "config.json")); err != nil || string(value) != layout.LegacyProxy {
			t.Fatal("lost proxy configuration", err)
		}
	}
}
