package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestManagedFilePublication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "asset")
	if err := installManagedFile(path, "first"); err != nil {
		t.Fatal(err)
	}
	if err := installManagedFile(path, "other"); !errors.Is(err, os.ErrExist) {
		t.Fatal("expected conflict", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "asset" {
		t.Fatal(files, err)
	}
	f, err := openConfigFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if data, err := os.ReadFile(path); err != nil || string(data) != "first" {
		t.Fatal(string(data), err)
	}
}

func TestManagedFileAccessRestart(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, AccessTablePath)
	if err := installManagedFile(path, accessTable); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		assets := accessChanges{root: root, files: accessFiles("80 443 8080")}
		if err := assets.install(); err != nil {
			t.Fatal(err)
		}
		if data, err := assets.read(AccessTablePath); err != nil || data != accessTable {
			t.Fatal(data, err)
		}
	}
}

func TestManagedFileWiFiRestart(t *testing.T) {
	_, j, _ := journalFixture(t)
	z := new(testZones)
	c := mockWiFiRecovery(t, z, map[wifiJournal]string{j: "retained"})
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	dir, err := c.wifiJournalDir(false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, j.Name+".json")
	alias := filepath.Join(dir, ".capybara-1234")
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	if got := c.RecoverWiFi(t.Context()); got == WiFiRecovered || len(z.events) != 0 {
		t.Fatal(got, z.events)
	}
	// 管理员解除额外链接后, 按原记录恢复并确认重试幂等.
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if got := c.RecoverWiFi(t.Context()); got != WiFiRecovered || len(z.events) == 0 {
		t.Fatal(got, z.events)
	}
	z.events = nil
	if got := c.RetryWiFi(t.Context()); got != WiFiRecovered || len(z.events) != 0 {
		t.Fatal("repeated recovery", got, z.events)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal(path, err)
	}
}

func TestManagedFileLimitsAndTimezone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LimitKeepPath)
	if err := installManagedFile(path, limitKeep); err != nil {
		t.Fatal(err)
	}
	if !trustedLimitFile(path, LimitKeepPath) {
		t.Fatal("rejected managed script")
	}
	c := &Client{timezoneRecoveryPath: filepath.Join(dir, "timezone.json")}
	record := timezoneRecord{Running: true, Enabled: true}
	if err := c.saveTimezoneRecord(record); err != nil {
		t.Fatal(err)
	}
	if got, err := c.timezoneRecord(); err != nil || got == nil || *got != record {
		t.Fatal(got, err)
	}
}

// 即使额外的硬链接符合临时文件命名, 也应保留全部路径, 等待管理员核对.
func TestManagedFileRecoveryRejectsExtraLinks(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, AccessTablePath)
	if err := installManagedFile(path, accessTable); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".capybara-1234", "backup"} {
		alias := filepath.Join(filepath.Dir(path), name)
		if err := os.Link(path, alias); err != nil {
			t.Fatal(err)
		}
		if _, err := (accessChanges{root: root}).read(AccessTablePath); !errors.Is(err, ErrManagementAccess) {
			t.Fatal("accepted unsafe linked file", err)
		}
		for _, file := range []string{path, alias} {
			if data, err := os.ReadFile(file); err != nil || string(data) != accessTable {
				t.Fatal("foreign file changed", file, err)
			}
		}
	}
}
