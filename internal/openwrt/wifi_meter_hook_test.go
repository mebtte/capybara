package openwrt

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/layout"
)

func TestWiFiMeterAccessUpgrade(t *testing.T) {
	accessHookV4 := strings.Replace(accessShell, "# capybara-access-v5", "# capybara-access-v4", 1)
	f := newAccessUpgrade(t, accessHookV4)
	f.rules = accessDeny
	if err := f.checkManagementUpgrade(t.Context(), f.root); err != nil || f.reloads != 0 {
		t.Fatal("unexpected trial change", err)
	}
	f.expectHook(t, accessHookV4)
	f.failure = "reload"
	if err := f.ensureManagementAccess(t.Context(), f.root); err == nil {
		t.Fatal("expected reload failure")
	}
	f.expectHook(t, accessHookV4)
	f.failure = ""
	if err := f.ensureManagementAccess(t.Context(), f.root); err != nil {
		t.Fatal(err)
	}
	f.expectHook(t, accessHook)
}

// 模拟备份清单已发布时掉电, 接着迁移到新版目录并重复安装. 管理员修改的入口保留原文.
func TestWiFiMeterNetHook(t *testing.T) {
	root := t.TempDir()
	if err := installManagedFile(filepath.Join(root, wifiMeterKeepPath), wifiMeterKeep); err != nil {
		t.Fatal(err)
	}
	if err := ensureWiFiMeterHook(root); err != nil {
		t.Fatal(err)
	}
	hookLayout(t, root)
	if err := migrateServiceHooks(root); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := ensureWiFiMeterHook(root); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range WiFiMeterAssetPaths {
		if !layout.TrustedLink(filepath.Join(root, name), filepath.Join(root, hookDir, filepath.Base(name))) {
			t.Fatal(name)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, wifiMeterKeepPath)); err != nil || string(data) != hookKeep(wifiMeterKeep) {
		t.Fatal("missing backup", err)
	}
	file := filepath.Join(root, wifiMeterNetPath)
	if err := os.WriteFile(file, []byte("# custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensureWiFiMeterHook(root); err == nil {
		t.Fatal("modified hook accepted")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "# custom" {
		t.Fatal("changed administrator file", err)
	}
}

func TestWiFiMeterNativeEvents(t *testing.T) {
	for _, hook := range []string{accessHook, wifiMeterNetHook} {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-n")
		cmd.Stdin = strings.NewReader(hook)
		if data, err := cmd.CombinedOutput(); err != nil || !strings.Contains(hook, wifiMeterProgram) {
			t.Fatal(err, string(data))
		}
	}
	// 用替身截获 shell 的所有外部调用. 计数失败后后续 hotplug 程序仍能执行.
	for _, action := range []string{"ifup", "reload", "ifupdate"} {
		script := strings.NewReplacer(
			"/usr/bin/ucode -", "probe",
			"logger -t", "log_event -t",
		).Replace(accessHook)
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `
probe() {
    if grep -q 'netdev capybara_wifi_traffic'; then echo wifi; return 1; fi
    echo other
}
log_event() { echo "$2"; }
`+script+"\necho next")
		cmd.Env = append(os.Environ(), "ACTION="+action)
		data, err := cmd.CombinedOutput()
		got := string(data)
		if err != nil || !strings.HasPrefix(got, "other\nwifi\ncapybara-wifi-traffic\n") || !strings.HasSuffix(got, "next\n") {
			t.Fatal(action, err, got)
		}
	}
}
