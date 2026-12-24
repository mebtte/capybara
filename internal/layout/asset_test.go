package layout

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServiceAssets(t *testing.T) {
	root := t.TempDir()
	seen := map[string]bool{}
	for _, name := range []string{"/etc/init.d/capybara-proxy", "/etc/init.d/capybara-dns", "/etc/init.d/capybara-doh",
		"/etc/hotplug.d/dhcp/96-capybara-proxy", "/etc/hotplug.d/iface/96-capybara-proxy"} {
		entry, target := filepath.Join(root, name), filepath.Join(root, AssetTarget(name))
		if seen[target] || entry == target {
			t.Fatal("shared target", name)
		}
		seen[target] = true
		path, err := AssetPath(root, name)
		if err != nil || path != target {
			t.Fatal(path, err)
		}
		for _, file := range []string{entry, target} {
			if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(entry, []byte(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, target); err != nil {
			t.Fatal(err)
		}
		if path, err := AssetPath(root, name); err != nil || path != entry {
			t.Fatal(path, err)
		}
		// 覆盖交换前中断, 重复安装和撤回入口后重新发布.
		for range 2 {
			for range 2 {
				if err := LinkAsset(root, name); err != nil || !TrustedLink(entry, target) {
					t.Fatal(err)
				}
			}
			if err := UnlinkAsset(root, name); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(entry); !os.IsNotExist(err) {
				t.Fatal("entry left behind")
			}
			if body, err := os.ReadFile(target); err != nil || string(body) != name {
				t.Fatal("lost script", err)
			}
		}
	}
}

func TestAssetConflict(t *testing.T) {
	const name = "/etc/init.d/capybara-dns"
	for _, state := range []string{"occupied", "foreign", "parent", "hardlink"} {
		t.Run(state, func(t *testing.T) {
			root := t.TempDir()
			entry, target := filepath.Join(root, name), filepath.Join(root, AssetTarget(name))
			for _, file := range []string{entry, target} {
				if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(target, []byte("admin"), 0755); err != nil {
				t.Fatal(err)
			}
			var err error
			switch state {
			case "occupied":
				err = os.WriteFile(entry, []byte("original"), 0755)
			case "foreign":
				err = os.Symlink(t.TempDir(), entry)
			case "parent":
				err = os.Chmod(filepath.Dir(target), 0777)
			case "hardlink":
				err = os.Link(target, entry)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := AssetPath(root, name); err == nil || LinkAsset(root, name) == nil || UnlinkAsset(root, name) == nil {
				t.Fatal("accepted conflicting asset")
			}
			if value, err := os.ReadFile(target); err != nil || string(value) != "admin" {
				t.Fatal("changed target", err)
			}
		})
	}
}
