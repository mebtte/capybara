package firmware

import (
	"archive/tar"
	"context"
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
)

func writeSyncFixture(t *testing.T, root, name, body string) string {
	t.Helper()
	full := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return full
}

func TestBuildBackupSync(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		root, db, base := backupFixture(t, legacy)
		want := map[string]string{
			base + "/webdav.json":                   `{"config":{"username":"user","password":"secret"}}`,
			base + "/webdav-rules.json":             `{"base":[{"value":"example.com"}]}`,
			base + "/webdav-proxy-outlets.json":     `{"base":[],"lastAt":2000}`,
			base + "/webdav-hosts.json":             `{"base":[{"name":"router.home"}]}`,
			base + "/webdav-dns-subscriptions.json": `{"base":[]}`,
			base + "/webdav-tasks.json":             `{"lastAt":1000}`,
			base + "/webdav-task-deletions.json":    `[{"id":"0123456789abcdef0123456789abcdef","endpoint":"11111111111111111111111111111111","token":"22222222222222222222222222222222"}]`,
			dnsConfig:                               `{"Rules":[]}`,
			dnsDir + "/enhanced":                    "0123456789abcdef0123456789abcdef",
			dnsDir + "/rules":                       "manifest",
			proxyConfig:                             `{"rules":{"direct":["example.com"]}}`,
			openwrt.RootCrontabPath: "15 0 * * * echo keep\n" +
				"0 0 * * * /usr/bin/capybara sync-rules # capybara-sync-rules-v1\n" +
				"9 0 * * * /usr/bin/capybara sync-proxy-outlets # capybara-sync-proxy-outlets-v2 daily 00:09 0\n" +
				"3 0 * * * /usr/bin/capybara sync-hosts # capybara-sync-hosts-v1\n" +
				"7 0 * * * /usr/bin/capybara backup-tasks # capybara-backup-tasks-v1\n",
		}
		for path, body := range want {
			writeSyncFixture(t, root, path, body)
		}
		old := []string{
			layout.Data + "/webdav.json.lock", layout.DataLink + "/webdav-hosts.json.lock",
			base + "/webdav-rules.json.lock", base + "/.webdav-1234", base + "/webdav-tasks.json.lock",
			"/etc/crontabs/.capybara-sync-rules.pending", "/etc/crontabs/.capybara-sync-rules.cleanup",
			"/etc/crontabs/.capybara-12345",
		}
		for _, path := range old[:5] {
			writeSyncFixture(t, root, path, "transient")
		}
		// 覆盖 sysupgrade 未登记代理目录以及原生清单包含重复副本两种情况.
		for _, registered := range []bool{false, true} {
			extra := append(old, base+"/webdav-notes")
			if registered {
				extra = append(extra, proxyConfig, proxyDir, proxyDir+"/template.json", openwrt.RootCrontabPath)
				for _, file := range webDAVFiles {
					extra = append(extra, layout.Data+"/"+file, layout.DataLink+"/"+file)
				}
			}
			native := nativeBackup(t, "", extra...)
			path, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			headers, files := readBackup(t, path)
			for name, content := range want {
				if headers[name].Mode != 0600 || string(files[name]) != content {
					t.Fatalf("invalid sync file %s", name)
				}
			}
			if h := headers[proxyDir+"/"]; h.Typeflag != tar.TypeDir || h.Mode != 0700 {
				t.Fatalf("proxy directory: %+v", h)
			}
			for _, name := range old {
				if _, ok := headers[name]; ok {
					t.Fatal("restored transient file", name)
				}
			}
			other := layout.DataLink
			if legacy {
				other = layout.Data
			}
			for _, name := range webDAVFiles {
				if files[other+"/"+name] != nil {
					t.Fatal("duplicated sync file", name)
				}
			}
			if string(files[base+"/webdav-notes"]) != "old" ||
				registered && string(files[proxyDir+"/template.json"]) != "old" {
				t.Fatal("incorrect native entries")
			}
		}
	}
}

func TestBuildBackupSyncPending(t *testing.T) {
	for _, name := range []string{"/etc/crontabs/.capybara-sync-rules.pending", "/etc/crontabs/.capybara-sync-rules.cleanup", proxyDir + "/transaction.json"} {
		root, db, _ := backupFixture(t, false)
		path := writeSyncFixture(t, root, name, "pending")
		native := nativeBackup(t, "")
		if file, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot); err == nil || file != "" {
			t.Fatal("accepted pending transaction", name)
		}
		if err := os.Rename(path, path+".resolved"); err != nil {
			t.Fatal(err)
		}
		if _, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot); err != nil {
			t.Fatal("retry", name, err)
		}
	}
}

func TestBuildBackupSyncUnsafe(t *testing.T) {
	for _, kind := range []string{"linked", "hardlink", "public", "outlets-public", "tasks-public", "deletions-link", "proxy-public", "proxy-link", "proxy-dir"} {
		t.Run(kind, func(t *testing.T) {
			root, db, data := backupFixture(t, false)
			source := writeSyncFixture(t, root, data+"/other", "private")
			var err error
			switch kind {
			case "linked":
				err = os.Symlink(source, filepath.Join(root, data, "webdav.json"))
			case "hardlink":
				err = os.Link(source, filepath.Join(root, data, "webdav-rules.json"))
			case "public":
				err = os.Chmod(writeSyncFixture(t, root, data+"/webdav-hosts.json", "private"), 0644)
			case "outlets-public":
				err = os.Chmod(writeSyncFixture(t, root, data+"/webdav-proxy-outlets.json", "private"), 0644)
			case "tasks-public":
				err = os.Chmod(writeSyncFixture(t, root, data+"/webdav-tasks.json", "private"), 0644)
			case "deletions-link":
				err = os.Symlink(source, filepath.Join(root, data, "webdav-task-deletions.json"))
			case "proxy-public":
				err = os.Chmod(writeSyncFixture(t, root, proxyConfig, "private"), 0644)
			case "proxy-link":
				err = os.Symlink(filepath.Dir(source), filepath.Join(root, proxyDir))
			case "proxy-dir":
				err = os.Chmod(filepath.Dir(writeSyncFixture(t, root, proxyConfig, "private")), 0755)
			}
			if err != nil {
				t.Fatal(err)
			}
			if file, err := buildBackup(t.Context(), root, t.TempDir(), nativeBackup(t, ""), db.Snapshot); err == nil || file != "" {
				t.Fatal("accepted unsafe file")
			}
		})
	}
}

func TestBuildBackupSyncChanged(t *testing.T) {
	root, db, base := backupFixture(t, false)
	native := nativeBackup(t, "", layout.DataLink+"/webdav-hosts.json")
	path := writeSyncFixture(t, root, base+"/webdav.json", "old")
	swap := func(ctx context.Context, f *os.File) error {
		if err := os.Rename(writeSyncFixture(t, root, base+"/.webdav-123", "new"), path); err != nil {
			return err
		}
		return db.Snapshot(ctx, f)
	}
	if file, err := buildBackup(t.Context(), root, t.TempDir(), native, swap); err == nil || file != "" {
		t.Fatal("accepted replacement during backup")
	}
	backup, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	_, files := readBackup(t, backup)
	if string(files[base+"/webdav.json"]) != "new" || files[layout.DataLink+"/webdav-hosts.json"] != nil {
		t.Fatal("retry retained stale files")
	}
}
