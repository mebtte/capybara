package layout

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestServiceDirectoryMigration(t *testing.T) {
	for _, name := range []string{Proxy, DNS, DoH} {
		t.Run(filepath.Base(name), func(t *testing.T) {
			root, _, _ := dataFixture(t)
			entry, target := filepath.Join(root, LegacyService(name)), filepath.Join(root, name)
			if err := PrepareService(root, name); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{entry, target} {
				if _, err := os.Lstat(dir); !os.IsNotExist(err) {
					t.Fatal("created an unused service", dir, err)
				}
			}
			mode := os.FileMode(0700)
			if name == DoH {
				mode = 0755
			}
			if err := os.Mkdir(entry, mode); err != nil {
				t.Fatal(err)
			}
			config, err := os.Create(filepath.Join(entry, "config.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer config.Close()
			if err := CheckService(root, name); err == nil {
				t.Fatal("accepted an empty new path while the original still exists")
			}
			// 断电时旧进程仍持有同一个文件, 新进程只能在交换完成后读写.
			if err := os.Symlink(target, target); err != nil {
				t.Fatal(err)
			}
			if err := CheckService(root, name); err == nil {
				t.Fatal("accepted incomplete exchange")
			}
			for range 2 {
				if err := PrepareService(root, name); err != nil {
					t.Fatal(err)
				}
				if err := CheckService(root, name); err != nil || !TrustedLink(entry, target) {
					t.Fatal(err)
				}
				before, _ := config.Stat()
				for _, dir := range []string{entry, target} {
					after, err := os.Stat(filepath.Join(dir, "config.json"))
					if err != nil || !os.SameFile(before, after) {
						t.Fatal("lost original file", dir, err)
					}
				}
			}
		})
	}
}

func TestServiceDirectoryConflict(t *testing.T) {
	for _, issue := range []string{"occupied", "redirect", "parent", "dangling", "public", "foreign-target"} {
		t.Run(issue, func(t *testing.T) {
			root, _, _ := dataFixture(t)
			entry, target := filepath.Join(root, LegacyDNS), filepath.Join(root, DNS)
			var err error
			switch issue {
			case "redirect":
				err = os.Symlink(t.TempDir(), entry)
			case "dangling":
				err = os.Symlink(target, entry)
			default:
				err = os.Mkdir(entry, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			switch issue {
			case "occupied":
				err = os.Mkdir(target, 0700)
			case "parent":
				err = os.Chmod(filepath.Dir(target), 0777)
			case "public":
				err = os.Chmod(entry, 0755)
			case "foreign-target":
				err = os.Symlink(t.TempDir(), target)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := os.Lstat(entry)
			for range 2 {
				if err := PrepareService(root, DNS); err == nil || CheckService(root, DNS) == nil {
					t.Fatal("accepted unsafe layout")
				}
			}
			if after, err := os.Lstat(entry); err != nil || !os.SameFile(before, after) {
				t.Fatal("changed original")
			}
		})
	}
}

func TestLegacyRelayFirstDoH(t *testing.T) {
	root, _, _ := dataFixture(t)
	old, target := filepath.Join(root, LegacyDoH), filepath.Join(root, DoH)
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	if err := EnsureLegacyDoH(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("new installation created a compatibility link", err)
	}
	if err := os.Mkdir(filepath.Join(root, LegacyProxy), 0700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := EnsureLegacyDoH(root); err != nil || !TrustedLink(old, target) {
			t.Fatal(err)
		}
	}
}
