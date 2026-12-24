package firmware

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/layout"
)

func TestBackupServiceDirectories(t *testing.T) {
	root, db, _ := backupFixture(t, false)
	for _, name := range serviceDirs {
		old := layout.LegacyService(name)
		if err := os.Mkdir(filepath.Join(root, old), 0700); err != nil {
			t.Fatal(err)
		}
		if name != layout.DoH {
			writeSyncFixture(t, root, old+"/config.json", "live")
		}
		if err := layout.PrepareService(root, name); err != nil {
			t.Fatal(err)
		}
	}
	file, err := buildBackup(t.Context(), root, t.TempDir(), nativeBackup(t, "", layout.LegacyDNS+"/config.json", layout.LegacyProxy), db.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	headers, data := readBackup(t, file)
	for _, dir := range serviceDirs {
		old := layout.LegacyService(dir)
		if h := headers[old]; h.Typeflag != tar.TypeSymlink || h.Linkname != dir {
			t.Fatal("lost compatibility link", h)
		}
		if h := headers[dir+"/"]; h.Typeflag != tar.TypeDir || h.Mode != 0700 {
			t.Fatal("lost private directory", h)
		}
		if dir != layout.DoH && string(data[dir+"/config.json"]) != "live" {
			t.Fatal("lost config", dir)
		}
		for name := range data {
			if strings.HasPrefix(name, old+"/") {
				t.Fatal("duplicate legacy content", name)
			}
		}
	}
}

func TestNativeServiceChain(t *testing.T) {
	root := t.TempDir()
	entries := map[string]string{"/etc/config/network": "", "/etc/shadow": ""}
	for _, name := range []string{"capybara-dns", "capybara-doh", "capybara-proxy"} {
		entry := "/etc/init.d/" + name
		target := layout.AssetTarget(entry)
		writeSyncFixture(t, root, entry, "script")
		if err := layout.LinkAsset(root, entry); err != nil {
			t.Fatal(err)
		}
		start := "/etc/rc.d/" + map[string]string{"capybara-dns": "S97", "capybara-doh": "S18", "capybara-proxy": "S98"}[name] + name
		if err := os.MkdirAll(filepath.Join(root, "/etc/rc.d"), 0755); err != nil {
			t.Fatal(err)
		}
		entries[start], entries[entry], entries[target] = "../init.d/"+name, target, ""
		if err := os.Symlink(entries[start], filepath.Join(root, start)); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{layout.DNS + "/relay-1234", layout.Proxy + "/dnsrelay-1234", layout.Proxy + "/mihomo-1"} {
		writeSyncFixture(t, root, path, "binary")
		entries[path] = ""
	}
	if err := os.Link(filepath.Join(root, layout.Proxy+"/mihomo-1"), filepath.Join(root, layout.Proxy+"/mihomo")); err != nil {
		t.Fatal(err)
	}
	entries[layout.Proxy+"/mihomo"] = layout.Proxy + "/mihomo-1"
	if err := checkNative(root, entries); err != nil {
		t.Fatal(err)
	}
	for name, target := range entries {
		delete(entries, name)
		if err := checkNative(root, entries); err == nil {
			t.Fatal("accepted incomplete backup", name)
		}
		entries[name] = target
	}
	for _, value := range []string{"/etc/shadow", "/etc/init.d/capybara-doh", ""} {
		entries["/etc/init.d/capybara-doh"] = value
		if err := checkNative(root, entries); err == nil {
			t.Fatal("accepted different boot target", value)
		}
	}
}

func TestBackupServiceConflict(t *testing.T) {
	root, db, _ := backupFixture(t, false)
	for _, dir := range []string{layout.DNS, layout.LegacyDNS} {
		writeSyncFixture(t, root, dir+"/config.json", "local")
	}
	if file, err := buildBackup(t.Context(), root, t.TempDir(), nativeBackup(t, ""), db.Snapshot); err == nil || file != "" {
		t.Fatal("accepted conflicting service directories")
	}
}
