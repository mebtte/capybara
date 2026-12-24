package dnsrelay

import (
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/layout"
)

func TestDoHConfigLayout(t *testing.T) {
	root := t.TempDir()
	proxy := filepath.Join(root, layout.Proxy)
	old := filepath.Join(root, layout.LegacyDoH)
	current := filepath.Join(root, layout.DoH)
	if got := dohConfigPath(proxy); got != filepath.Join(current, "config.json") {
		t.Fatal(got)
	}
	if err := os.MkdirAll(old, 0755); err != nil {
		t.Fatal(err)
	}
	path := dohConfigPath(proxy)
	if path != filepath.Join(old, "config.json") {
		t.Fatal(path)
	}
	if err := os.WriteFile(path, []byte("prior"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := layout.PrepareService(root, layout.DoH); err != nil {
		t.Fatal(err)
	}
	if got := dohConfigPath(proxy); got != filepath.Join(current, "config.json") {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "prior" {
		t.Fatal("迁移前启动的转发器失去原有配置", err)
	}
}
