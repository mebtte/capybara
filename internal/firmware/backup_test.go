package firmware

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func backupFixture(t *testing.T, legacy bool) (string, *store.Store, string) {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"/etc/rc.d", "/etc/init.d", "/usr/bin", "/lib/upgrade/keep.d", "/opt/capybara/init.d"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	link("/etc/rc.d/S95capybara", "../init.d/capybara")
	link("/etc/rc.d/K10capybara", layout.Init)
	link(openwrt.AccessKeepPath, "/opt/capybara/hooks/capybara-access")
	for name, target := range map[string]string{layout.Bin: layout.Program, layout.Init: layout.Script} {
		if !legacy {
			link(name, filepath.Join(root, target))
			name = target
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	data := layout.DataLink
	if !legacy {
		data = layout.Data
		link(layout.DataLink, filepath.Join(root, data))
	}
	db, err := store.Open(filepath.Join(root, data, "capybara.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SetPort(t.Context(), 9999); err != nil {
		t.Fatal(err)
	}
	return root, db, data
}

func nativeBackup(t *testing.T, omit string, extra ...string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "native-*")
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	names := []string{"etc/config/network", "etc/shadow", "/etc/uci-defaults/10_disable_services",
		"opt/capybara/hooks/capybara-access", "opt/capybara/data/capybara.db", "etc/capybara/capybara.db-journal"}
	for _, name := range append(names, extra...) {
		if name == omit {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: 3}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("old")); err != nil {
			t.Fatal(err)
		}
	}
	if err := backupLink(tw, openwrt.AccessKeepPath, "/opt/capybara/hooks/capybara-access"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(tw.Close(), gz.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

func TestBuildBackup(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		root, db, data := backupFixture(t, legacy)
		native := nativeBackup(t, "")
		for range 2 {
			name, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			checkBackup(t, name, data)
		}
	}
}

func readBackup(t *testing.T, file string) (map[string]tar.Header, map[string][]byte) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Mode() != 0600 {
		t.Fatal("backup mode", info, err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	entries := map[string]tar.Header{}
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		name := "/" + h.Name
		if _, exists := entries[name]; exists || !filepath.IsLocal(h.Name) {
			t.Fatal("duplicate or unsafe entry", name)
		}
		entries[name] = *h
		files[name], err = io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
	}
	return entries, files
}

func checkBackup(t *testing.T, file, data string) {
	t.Helper()
	entries, files := readBackup(t, file)
	if entries[data+"/"].Mode != 0700 || entries[data+"/capybara.db"].Mode != 0600 ||
		entries["/etc/rc.d/S95capybara"].Linkname != "../init.d/capybara" ||
		entries["/etc/rc.d/K10capybara"].Linkname != "../init.d/capybara" ||
		files["/etc/capybara/capybara.db-journal"] != nil ||
		string(files["/etc/uci-defaults/10_disable_services"]) != "old" ||
		string(files["/etc/config/network"]) != "old" || string(files["/etc/shadow"]) != "old" {
		t.Fatal("incorrect system backup")
	}
	for name, target := range map[string]string{layout.Bin: layout.Program, layout.Init: layout.Script} {
		if data == layout.Data {
			if entries[name].Linkname != target || entries[layout.DataLink].Linkname != layout.Data {
				t.Fatal("link lost", name)
			}
			name = target
		}
		if entries[name].Mode != 0755 || string(files[name]) != name {
			t.Fatal("program lost", name)
		}
	}
	// 还原后用实际 SQLite 接口验证, 排除直接采用用户原生备份里旧副本的情况.
	dbPath := filepath.Join(t.TempDir(), "restored", "capybara.db")
	if err := os.Mkdir(filepath.Dir(dbPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, files[data+"/capybara.db"], 0600); err != nil {
		t.Fatal(err)
	}
	copy, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.Close()
	if port, err := copy.Port(t.Context()); err != nil || port != 9999 {
		t.Fatal(port, err)
	}
}

func TestBuildBackupFailure(t *testing.T) {
	root, db, _ := backupFixture(t, false)
	native := nativeBackup(t, "")
	damaged := nativeBackup(t, "")
	info, err := os.Stat(damaged)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(damaged, info.Size()-4); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{damaged, nativeBackup(t, "etc/shadow"), nativeBackup(t, "opt/capybara/hooks/capybara-access")} {
		if file, err := buildBackup(t.Context(), root, t.TempDir(), bad, db.Snapshot); err == nil || file != "" {
			t.Fatal("accepted incomplete backup", bad)
		}
	}
	fail := func(context.Context, *os.File) error { return os.ErrPermission }
	if file, err := buildBackup(t.Context(), root, t.TempDir(), native, fail); err == nil || file != "" {
		t.Fatal("accepted failed snapshot")
	}
	if err := os.Chmod(filepath.Join(root, layout.Program), 0777); err != nil {
		t.Fatal(err)
	}
	if file, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot); err == nil || file != "" {
		t.Fatal("accepted unsafe installation")
	}
}

func TestBuildBackupPending(t *testing.T) {
	for _, pending := range []string{"wifi-pending/device.json", "capybara.db.capybara-update-v2-123.owner",
		"task-pending.json", "task-cleanup.json"} {
		root, db, data := backupFixture(t, false)
		file := filepath.Join(root, data, pending)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("pending"), 0600); err != nil {
			t.Fatal(err)
		}
		native := nativeBackup(t, "")
		if _, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot); err == nil {
			t.Fatal("accepted pending state", pending)
		}
		if err := os.Rename(file, file+".resolved"); err != nil {
			t.Fatal(err)
		}
		if _, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot); err != nil {
			t.Fatal("retry", pending, err)
		}
	}
}
