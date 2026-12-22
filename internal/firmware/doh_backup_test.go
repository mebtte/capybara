package firmware

import (
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/openwrt"
)

func TestDoHBackup(t *testing.T) {
	root := t.TempDir()
	entries := map[string]string{"/etc/config/network": "", "/etc/shadow": ""}
	for _, name := range openwrt.DoHAssetPaths {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(name) == "/etc/rc.d" {
			entries[name] = "../init.d/capybara-doh"
			if err := os.Symlink(entries[name], path); err != nil {
				t.Fatal(err)
			}
		} else {
			entries[name] = ""
			if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := checkNative(root, entries); err != nil {
		t.Fatal(err)
	}
	for _, name := range openwrt.DoHAssetPaths {
		value := entries[name]
		delete(entries, name)
		if err := checkNative(root, entries); err == nil {
			t.Fatalf("missing %s", name)
		}
		entries[name] = value
	}
}
