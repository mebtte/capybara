package platform

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/rebootlock"
)

func legacyService(t *testing.T) (platform, string) {
	t.Helper()
	p := platform{root: t.TempDir()}
	for _, dir := range []string{layout.Dir, layout.LegacyDNS, "/etc/rc.d", filepath.Dir(service), filepath.Dir(keep)} {
		if err := os.MkdirAll(p.path(dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	relay := []byte("old relay")
	digest := digestOf(relay)
	legacy := script(layout.LegacyDNS, digest)
	// 固定旧发布版在此程序摘要下生成的脚本, 保障模板更新后仍能识别旧入口.
	if digestOf(legacy) != "108f4e977f0736647f14ec4ebd68647ea8cbedda4d9527eb5b31155036d4cff7" {
		t.Fatal("旧版启动脚本发生改变")
	}
	for _, f := range []struct {
		path string
		mode os.FileMode
		body []byte
	}{
		{layout.LegacyDNS + "/relay-" + digest, 0700, relay},
		{layout.LegacyDNS + "/rules", 0600, []byte("{}")},
		{service, 0755, legacy},
		{keep, 0644, []byte(legacyBackup)},
	} {
		if err := os.WriteFile(p.path(f.path), f.body, f.mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(p.root); !errors.Is(err, ErrConflict) {
		t.Fatal("旧目录尚未交换时应暂停迁移", err)
	}
	if err := layout.PrepareService(p.root, layout.DNS); err != nil {
		t.Fatal(err)
	}
	return p, digest
}

func TestMigrateService(t *testing.T) {
	for _, stage := range []string{"disabled", "after-keep", "before-link"} {
		t.Run(stage, func(t *testing.T) {
			p, digest := legacyService(t)
			if stage != "disabled" {
				for _, name := range []string{start, stop} {
					if err := os.Symlink("../init.d/capybara-dns", p.path(name)); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(p.path(keep), []byte(backup), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "before-link" {
				if err := os.WriteFile(p.path(service), script(layout.DNS, digest), 0755); err != nil {
					t.Fatal(err)
				}
				target := p.path(layout.AssetTarget(service))
				if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, target); err != nil {
					t.Fatal(err)
				}
			}
			// 迁移后旧进程和面板继续共用一把锁, 待旧进程退出即可重试.
			lock, err := rebootlock.Exclusive(p.path(layout.LegacyDNS + "/config.lock"))
			if err != nil {
				t.Fatal(err)
			}
			err = Migrate(p.root)
			lock.Close()
			if !errors.Is(err, rebootlock.ErrBusy) {
				t.Fatal(err)
			}
			for range 2 {
				if err := Migrate(p.root); err != nil {
					t.Fatal(err)
				}
			}
			wantLinks := 2
			if stage == "disabled" {
				wantLinks = 0
			}
			d, err := p.inspect()
			if err != nil || !bytes.Equal(d.script, script(layout.DNS, digest)) || string(d.keep) != backup ||
				!layout.TrustedLink(p.path(service), p.path(layout.AssetTarget(service))) || d.links != wantLinks {
				t.Fatal(d.entry, d.links, err)
			}
			if stage != "disabled" {
				checkBoot(t, p, digest)
			}
		})
	}
}

// 从开机链接读取实际脚本, 模拟 procd 独立执行开机与接口重载逻辑.
func checkBoot(t *testing.T, p platform, digest string) {
	t.Helper()
	data, err := os.ReadFile(p.path(start))
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(string(data), layout.DNS, p.path(layout.DNS))
	cmd := exec.Command("sh", "-c", body+`
procd_open_instance() { :; }
procd_set_param() { if [ "$1" = command ]; then echo "$2 $3"; fi; }
procd_close_instance() { :; }
procd_send_signal() { echo "$*"; }
start_service
reload_service
`)
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != p.path(layout.DNS+"/relay-"+digest)+" rules\ncapybara-dns rules 1\n" {
		t.Fatal(string(output), err)
	}
}

func TestMigratePreservesCustomFiles(t *testing.T) {
	for _, name := range []string{service, keep, "relay"} {
		t.Run(filepath.Base(name), func(t *testing.T) {
			p, digest := legacyService(t)
			if name == "relay" {
				name = layout.DNS + "/relay-" + digest
			}
			if err := os.WriteFile(p.path(name), []byte("custom"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := Migrate(p.root); !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(p.path(name)); err != nil || string(data) != "custom" {
				t.Fatal(string(data), err)
			}
			if st, err := os.Lstat(p.path(service)); err != nil || !st.Mode().IsRegular() {
				t.Fatal(st, err)
			}
		})
	}
}
