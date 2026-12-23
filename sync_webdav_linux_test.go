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
	"capybara/internal/tasks"
	"capybara/internal/webdav"
)

// 在独立进程保存和删除任务, 让备份进程只依赖任务表和已持久化的删除记录.
func editStandaloneTask(t *testing.T, action string) {
	t.Helper()
	ctx := t.Context()
	device := openwrt.New()
	manager := openwrt.NewTaskManager(device)
	if action == "create-backup-task" {
		_, err := manager.Change(ctx, openwrt.TaskChange{Timezone: "UTC", Definition: &tasks.Definition{
			Name: "磁盘检查", Code: "df -h /", Interpreter: "sh", Timeout: 2,
			Plans: []tasks.Plan{{Kind: "daily", Cron: "0 8 * * *"}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	m := rulesync.New("/", device, proxy.New())
	m.BindTasks(manager)
	if action == "restore-backup-task" {
		// 自动备份已关闭. 用户核对后恢复原 ID, 保留时间规则并验证本机计划已停用.
		remote, err := m.RemoteTasks(ctx)
		if err != nil || len(remote) != 1 || remote[0].Local || remote[0].Action != tasks.ActionReboot {
			t.Fatal("expected remote reboot preset", err)
		}
		if err := m.RestoreTask(ctx, remote[0].ID, remote[0].Revision, "UTC"); err != nil {
			t.Fatal(err)
		}
		rows, _, err := manager.BackupSnapshot(ctx)
		if err != nil || len(rows) != 2 || rows[1].ID != remote[0].ID || rows[1].Action != tasks.ActionReboot ||
			len(rows[1].Plans) != 1 || rows[1].Plans[0] != (tasks.Plan{Kind: "daily", Cron: "0 4 * * *"}) {
			t.Fatal("unexpected restored task", err)
		}
		return
	}
	rows, _, err := manager.BackupSnapshot(ctx)
	if err != nil || len(rows) != 1 || rows[0].Name != "磁盘检查" {
		t.Fatal("expected a single local task", err)
	}
	s, err := m.Job(webdav.Tasks).Status(ctx)
	if err != nil || !s.Enabled {
		t.Fatal(s, err)
	}
	if err := m.DeleteTask(ctx, rows[0].ID, rows[0].Revision, s.DeleteRevision); err != nil {
		t.Fatal(err)
	}
}

// 在 OpenWrt 调试机的隔离根目录中运行真实命令和 UCI. dnsmasq 替身只记录重载次数.
func TestWebDAVStandaloneOpenWrt(t *testing.T) {
	if task := os.Getenv("CAPYBARA_TEST_DAV_WORKER"); task != "" {
		if _, err := os.Stat("/standalone.test"); err != nil {
			t.Fatal("requires isolated root")
		}
		switch task {
		case "recover-schedules":
			if err := openwrt.New().RecoverRuleSyncSchedule(t.Context()); err != nil {
				t.Fatal(err)
			}
			return
		case "create-backup-task", "delete-backup-task", "restore-backup-task":
			editStandaloneTask(t, task)
			return
		case "sync-hosts", "sync-rules", "backup-tasks":
		default:
			t.Fatal("unexpected standalone test command")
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
	put("/etc/init.d/cron", []byte("#!/bin/sh\ncase \"$1\" in running|enabled) exit 0;; reload) echo reload >> /tmp/cron-events;; *) exit 1;; esac\n"), 0700)
	put("/usr/sbin/crond", nil, 0700)
	put("/bin/ubus", []byte("#!/bin/sh\necho \"$@\" >> /tmp/reboots\n"), 0700)
	put("/dev/null", nil, 0600)
	put("/etc/hosts", []byte("127.0.0.1 localhost\n"), 0600)
	put("/etc/config/dhcp", []byte("config dnsmasq\n option domain 'lan'\nconfig domain\n option name 'admin.example'\n option ip '192.0.2.8'\n"), 0600)
	put("/etc/config/system", []byte("config system\n option zonename 'UTC'\n"), 0600)
	const rules = "/usr/bin/capybara sync-rules # capybara-sync-rules-v1\n"
	const hosts = "/usr/bin/capybara sync-hosts # capybara-sync-hosts-v1\n"
	const backupCommand = "/usr/bin/capybara backup-tasks # capybara-backup-tasks-v1\n"
	const backupLine = "7 0 * * * " + backupCommand
	put(openwrt.RootCrontabPath, []byte("0 * * * * "+rules+"0 * * * * "+hosts+"7 * * * * "+backupCommand), 0600)
	var mu sync.Mutex
	files := map[string]string{
		"/proxy-rules.json": `{"version":1,"rules":[{"id":"12345678","mode":"proxy","value":"work.example","remark":"工作"}]}`,
		"/hosts.json":       `{"version":1,"hosts":[{"name":"docs.lan","ip":"192.0.2.9"}]}`,
		"/tasks.json":       `{"version":1,"tasks":[{"id":"0123456789abcdef0123456789abcdef","name":"重启","action":"reboot","plans":[{"kind":"daily","cron":"0 4 * * *"}]}]}`,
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
	// 重复启动后仅重载一次, 后续各独立命令直接读取迁移后的计划.
	for range 2 {
		launch("recover-schedules")
	}
	if read(openwrt.RootCrontabPath) != "0 0 * * * "+rules+"3 0 * * * "+hosts+backupLine || read("/tmp/cron-events") != "reload\n" {
		t.Fatal("daily schedule upgrade failed")
	}
	launch("create-backup-task")
	cron := read(openwrt.RootCrontabPath)
	for range 2 {
		launch("sync-hosts")
		launch("sync-rules")
		launch("backup-tasks")
		for _, name := range []string{"webdav-hosts.json", "webdav-rules.json", "webdav-tasks.json"} {
			var status struct {
				LastAt int64
				Error  string
			}
			if err := json.Unmarshal([]byte(read(filepath.Join(layout.DataLink, name))), &status); err != nil || status.LastAt == 0 || status.Error != "" {
				t.Fatal(status, err)
			}
		}
	}
	// 远端已有的重启预设只保留在网盘. 本机删除只影响当前脚本.
	if table := read(openwrt.RootCrontabPath); table != cron || strings.Contains(table, "0123456789abcdef0123456789abcdef") {
		t.Fatal("backup modified local tasks", table)
	}
	mu.Lock()
	backup := files["/tasks.json"]
	mu.Unlock()
	if strings.Count(backup, "df -h /") != 1 || strings.Count(backup, "reboot") != 1 || strings.Contains(backup, "enabled") {
		t.Fatal("unexpected task backup", backup)
	}
	launch("delete-backup-task")
	queue := filepath.Join(root, layout.DataLink, "webdav-task-deletions.json")
	if info, err := os.Stat(queue); err != nil || info.Mode() != 0600 {
		t.Fatal("missing private deletion queue", err)
	}
	launch("backup-tasks")
	if _, err := os.Stat(queue); !os.IsNotExist(err) {
		t.Fatal("unexpected deletion queue", err)
	}
	// 任务备份停用后再次调用保持上次结果.
	table := strings.Replace(read(openwrt.RootCrontabPath), backupLine, "", 1)
	put(openwrt.RootCrontabPath, []byte(table), 0600)
	launch("create-backup-task")
	launch("backup-tasks")
	launch("restore-backup-task")
	if _, err := os.Stat(filepath.Join(root, "/tmp/reboots")); !os.IsNotExist(err) || strings.Contains(read(openwrt.RootCrontabPath), "run-task scheduled") {
		t.Fatal("restore scheduled or triggered a reboot", err)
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
	if backup := files["/tasks.json"]; strings.Contains(backup, "df -h /") || strings.Count(backup, "reboot") != 1 {
		t.Fatal("unexpected backup after deletion", backup)
	}
	if len(files) != 3 || !strings.Contains(files["/hosts.json"], "192.0.2.10") || strings.Contains(files["/hosts.json"], "admin.example") {
		t.Fatal(files)
	}
}
