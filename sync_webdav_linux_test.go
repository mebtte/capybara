//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/rulesync"
	"capybara/internal/store"
	"capybara/internal/webdav"
)

// 在 OpenWrt 调试机的隔离根目录中运行真实命令和 UCI. dnsmasq 替身只记录重载次数.
func TestWebDAVStandaloneOpenWrt(t *testing.T) {
	if task := os.Getenv("CAPYBARA_TEST_DAV_WORKER"); task != "" {
		if _, err := os.Stat("/standalone.test"); err != nil || (task != "sync-hosts" && task != "sync-rules") {
			t.Fatal("requires isolated root")
		}
		if err := run("", store.DefaultPath, []string{task}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if os.Getenv("CAPYBARA_TEST_WEBDAV") != "1" {
		t.Skip("set CAPYBARA_TEST_WEBDAV=1 on OpenWrt")
	}
	if _, err := os.Stat("/etc/openwrt_release"); err != nil || os.Geteuid() != 0 {
		t.Fatal("requires OpenWrt root")
	}
	root := t.TempDir()
	for _, dir := range []string{"etc/config", "etc/crontabs", "etc/init.d", "etc/capybara", "tmp/.uci", "var/run", "opt", "bin", "dev"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name string, body []byte, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, pattern := range []string{"/proc/self/exe", "/bin/busybox", "/lib/ld-musl-aarch64.so.1", "/lib/libgcc_s.so.1", "/lib/libuci.so.*", "/lib/libubox.so.*", "/usr/lib/libucode.so.*", "/usr/lib/libjson-c.so.5", "/usr/bin/ucode", "/usr/lib/ucode/uci.so", "/usr/lib/ucode/fs.so"} {
		names, err := filepath.Glob(pattern)
		if err != nil || len(names) == 0 {
			t.Fatal(pattern, err)
		}
		for _, name := range names {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if name == "/proc/self/exe" {
				name = "/standalone.test"
			}
			if name == "/bin/busybox" {
				name = "/bin/sh"
			}
			put(name, data, 0700)
		}
	}
	put("/etc/init.d/dnsmasq", []byte("#!/bin/sh\necho \"$1\" >> /tmp/dns-events\n"), 0700)
	put("/dev/null", nil, 0600)
	put("/etc/hosts", []byte("127.0.0.1 localhost\n"), 0600)
	put("/etc/config/dhcp", []byte("config dnsmasq\n option domain 'lan'\nconfig domain\n option name 'admin.example'\n option ip '192.0.2.8'\n"), 0600)
	put(openwrt.RootCrontabPath, []byte("0 * * * * /usr/bin/capybara sync-rules # capybara-sync-rules-v1\n0 * * * * /usr/bin/capybara sync-hosts # capybara-sync-hosts-v1\n"), 0600)
	var mu sync.Mutex
	files := map[string]string{
		"/proxy-rules.json": `{"version":1,"rules":[{"id":"12345678","mode":"proxy","value":"work.example","remark":"工作"}]}`,
		"/hosts.json":       `{"version":1,"hosts":[{"name":"docs.lan","ip":"192.0.2.9"}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		file := r.URL.Path
		body, found := files[file]
		tag := fmt.Sprintf("%q", openwrt.Revision(body))
		switch r.Method {
		case "GET":
			if !found {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("ETag", tag)
			io.WriteString(w, body)
		case "PUT":
			if found && r.Header.Get("If-Match") != tag || !found && r.Header.Get("If-None-Match") != "*" {
				w.WriteHeader(412)
				return
			}
			data, _ := io.ReadAll(r.Body)
			files[file] = string(data)
			w.WriteHeader(201)
		case "DELETE":
			delete(files, file)
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	m := rulesync.New(root, openwrt.New(), proxy.New())
	s, err := m.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(t.Context(), "save", s.Revision, webdav.Config{Address: srv.URL}); err != nil {
		t.Fatal(err)
	}
	launch := func(action string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/standalone.test", "-test.run=^TestWebDAVStandaloneOpenWrt$")
		cmd.Dir = "/"
		cmd.Env = []string{"CAPYBARA_TEST_DAV_WORKER=" + action}
		cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: root}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(action, err, string(out))
		}
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for range 2 {
		launch("sync-hosts")
		launch("sync-rules")
		for _, name := range []string{"webdav-hosts.json", "webdav-rules.json"} {
			var status struct {
				LastAt int64
				Error  string
			}
			if err := json.Unmarshal([]byte(read(filepath.Join(layout.DataLink, name))), &status); err != nil || status.LastAt == 0 || status.Error != "" {
				t.Fatal(status, err)
			}
		}
	}
	dhcp := read("/etc/config/dhcp")
	if !strings.Contains(dhcp, "admin.example") || !strings.Contains(dhcp, "docs.lan") || !strings.Contains(dhcp, "host-v1") || strings.Count(read("/tmp/dns-events"), "reload") != 1 {
		t.Fatal(dhcp)
	}
	if c := read(proxy.Root + "/config.json"); !strings.Contains(c, "work.example") || !strings.Contains(c, "工作") {
		t.Fatal("missing custom rule")
	}
	// 新进程读取外部 UCI 编辑, 只上传受管记录.
	put("/etc/config/dhcp", []byte(strings.ReplaceAll(dhcp, "192.0.2.9", "192.0.2.10")), 0600)
	launch("sync-hosts")
	mu.Lock()
	defer mu.Unlock()
	if len(files) != 2 || !strings.Contains(files["/hosts.json"], "192.0.2.10") || strings.Contains(files["/hosts.json"], "admin.example") {
		t.Fatal(files)
	}
}
