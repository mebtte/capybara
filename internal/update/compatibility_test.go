package update

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseUpgradeWindow(t *testing.T) {
	// 跨主版本且补丁号有跳跃. 从目标版的上一个正式版开始计数.
	var sources []string
	for i := 30; i > 0; i-- {
		sources = append(sources, fmt.Sprintf("0.9.%d", 2*i))
	}
	history := strings.Join(sources, ",")
	c := NewClient()
	c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(http.StatusOK, strings.Replace(metadata("asset"), "1.12.2", history, 1)), nil
	})
	r, err := c.Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, current := range []string{"0.9.60", "0.9.2", "00.09.002"} {
		if err := r.CheckUpgrade(current); err != nil {
			t.Errorf("%s: %v", current, err)
		}
	}
	for _, current := range []string{"0.9.0", "0.9.59", "1.12.3", "2.0.0", ""} {
		if err := r.CheckUpgrade(current); err != ErrIncompatible {
			t.Errorf("%s: %v", current, err)
		}
	}
	// 即使首项匹配, 仍要校验剩余名单.
	r.UpgradeFrom += ",0.9.0"
	if err := r.CheckUpgrade("0.9.60"); err != ErrInvalidRelease {
		t.Fatalf("oversized list: %v", err)
	}
}

func TestInvalidUpgradeSources(t *testing.T) {
	const note = "<!-- capybara-upgrade-from:1.0.1 -->"
	for _, body := range []string{
		"", "1.0.1", strings.TrimSuffix(note, " -->"), "text\n" + note, note + "\n" + note,
		"<!-- capybara-upgrade-from:1.0.1, -->", "<!-- capybara-upgrade-from:1.0.1,1.0.01 -->",
		"<!-- capybara-upgrade-from:1.0.1,1.0.2 -->", "<!-- capybara-upgrade-from:2.0.0,1.0.1 -->",
		"<!-- capybara-upgrade-from:1.0.1,beta -->",
	} {
		r := Release{Version: "2.0.0", UpgradeFrom: upgradeSources(body)}
		if err := r.CheckUpgrade("1.0.1"); err != ErrInvalidRelease {
			t.Errorf("invalid notes %q: %v", body, err)
		}
	}
}

func TestTrialUpgradeSource(t *testing.T) {
	dir := t.TempDir()
	tx := trial(filepath.Join(dir, downloadPrefix+"123"), filepath.Join(dir, "installed"), filepath.Join(dir, "state"))
	const original = "#!/bin/sh\n[ \"$1\" = version ] || exit 1\necho 0.0.7\n"
	if err := os.WriteFile(tx.target, []byte(original), 0755); err != nil {
		t.Fatal(err)
	}
	trialFile(t, tx.database, "live")
	trialFile(t, tx.snapshot, "snapshot")
	trialFile(t, tx.executable, "candidate")
	if err := os.Chmod(tx.executable, 0755); err != nil {
		t.Fatal(err)
	}
	registerUpdate(t, tx.database, tx)
	if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	if err := tx.CheckUpgrade(t.Context(), "1.0.0", "0.0.8"); err != ErrIncompatible {
		t.Fatal("accepted an incompatible source", err)
	}
	checkTrialFile(t, tx.target, original)
	checkTrialFile(t, tx.database, "live")
	if err := tx.CheckUpgrade(t.Context(), "1.0.0", "0.0.8,0.0.7"); err != nil {
		t.Fatal(err)
	}
	// 仍返回相同版本号的原位修改也要在打开数据库前识别.
	if err := os.WriteFile(tx.target, []byte(original+"# changed\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := tx.CheckUpgrade(t.Context(), "1.0.0", "0.0.7"); err != ErrVerification {
		t.Fatal("accepted an in-place change", err)
	}
	changeUpdateFile(t, tx.target, true)
	if err := tx.CheckUpgrade(t.Context(), "1.0.0", "0.0.7"); err != ErrVerification {
		t.Fatal("accepted a replacement program", err)
	}
}
