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
	"time"

	"capybara/internal/doh"
	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/rulesync"
	"capybara/internal/store"
	"capybara/internal/tasks"
	"capybara/internal/webdav"
)

// 各用一个独立进程调整周期和开关, 校验下次运行时间及重启后从任务表还原的计划.
func changeStandaloneBackup(t *testing.T, action string) {
	ctx := t.Context()
	device := openwrt.New()
	m := rulesync.New("/", device, proxy.New())
	m.BindTasks(openwrt.NewTaskManager(device))
	job := m.Job(webdav.Tasks)
	before, err := job.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hourly := openwrt.SyncPlan{Kind: "hour", Time: "00:07"}
	cmd := rulesync.Command{Action: action, Revision: before.Revision}
	if action == "schedule" {
		cmd.Plan = &hourly
	}
	work, err := job.Start(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if work != nil {
		if err := work(ctx); err != nil {
			t.Fatal(err)
		}
	}
	after, err := job.Status(ctx)
	if err != nil || after.Plan != hourly || after.Timezone != "UTC" || after.Cron != "" {
		t.Fatal(after, err)
	}
	if action == "schedule" {
		if !after.Enabled || time.Unix(after.NextAt, 0).UTC().Minute() != 7 || after.LastAt != before.LastAt {
			t.Fatal(after)
		}
	} else if after.Enabled || after.NextAt != 0 || after.DeleteRevision != "" {
		t.Fatal(after)
	}
}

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
		case "migrate-layout":
			if err := layout.PrepareData("/", true); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{layout.Proxy, layout.DNS} {
				if err := layout.PrepareService("/", name); err != nil {
					t.Fatal(err)
				}
			}
			return
		case "recover-schedules":
			if err := openwrt.New().RecoverRuleSyncSchedule(t.Context()); err != nil {
				t.Fatal(err)
			}
			return
		case "create-backup-task", "delete-backup-task", "restore-backup-task":
			editStandaloneTask(t, task)
			return
		case "schedule", "disable", "sync":
			changeStandaloneBackup(t, task)
			return
		case "check-outlet-in-use":
			if err := run("", store.DefaultPath, []string{"sync-proxy-outlets"}); err == nil {
				t.Fatal("expected referenced group to block deletion")
			}
			return
		case "sync-hosts", "sync-rules", "sync-proxy-outlets", "backup-tasks":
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
	for _, dir := range []string{"etc/config", "etc/crontabs", "etc/init.d", layout.DataLink, "tmp/.uci", "var/run", layout.Dir, layout.LegacyProxy, layout.LegacyDNS, "bin", "dev"} {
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
	put(layout.Bin, nil, 0700)
	put("/bin/ubus", []byte("#!/bin/sh\necho \"$@\" >> /tmp/reboots\n"), 0700)
	put("/dev/null", nil, 0600)
	put("/etc/hosts", []byte("127.0.0.1 localhost\n"), 0600)
	put("/etc/config/dhcp", []byte("config dnsmasq\n option domain 'lan'\nconfig domain\n option name 'admin.example'\n option ip '192.0.2.8'\n"), 0600)
	put("/etc/config/system", []byte("config system\n option zonename 'UTC'\n"), 0600)
	const rules = "/usr/bin/capybara sync-rules # capybara-sync-rules-v1\n"
	const hosts = "/usr/bin/capybara sync-hosts # capybara-sync-hosts-v1\n"
	const backupCommand = "/usr/bin/capybara backup-tasks # capybara-backup-tasks-v1\n"
	const backupLine = "7 0 * * * " + backupCommand
	const outletsLine = "9 0 * * * /usr/bin/capybara sync-proxy-outlets # capybara-sync-proxy-outlets-v2 daily 00:09 0\n"
	put(openwrt.RootCrontabPath, []byte("0 * * * * "+rules+"0 * * * * "+hosts+"7 * * * * "+backupCommand+outletsLine), 0600)
	var mu sync.Mutex
	files := map[string]string{
		"/proxy-outlets.json": `{"version":1,"subscriptions":[{"id":"s0123456789abcdef","name":"订阅","url":"https://example.org/sub","autoUpdate":true,"updateHours":12}],"groups":[{"id":"g0123456789abcdef","name":"分组","strategy":"fallback","members":[{"subscription":"s0123456789abcdef","all":true}]}]}`,
		"/proxy-rules.json":   `{"version":1,"rules":[{"id":"12345678","mode":"proxy","value":"work.example","remark":"工作"}]}`,
		"/hosts.json":         `{"version":1,"hosts":[{"name":"docs.lan","ip":"192.0.2.9"}]}`,
		"/tasks.json":         `{"version":1,"tasks":[{"id":"0123456789abcdef0123456789abcdef","name":"重启","action":"reboot","plans":[{"kind":"daily","cron":"0 4 * * *"}]}]}`,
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
	// 父进程只向隔离目录写入连接信息, 代理及其计划由 chroot 内的工作进程读取.
	m := rulesync.New(root, openwrt.New(), nil)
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
	// 在隔离根目录中迁移已保存的凭据和服务目录. 此后只启动各独立命令.
	for range 2 {
		launch("migrate-layout")
		launch("recover-schedules")
	}
	if read(openwrt.RootCrontabPath) != "0 0 * * * "+rules+"3 0 * * * "+hosts+backupLine+outletsLine || read("/tmp/cron-events") != "reload\n" {
		t.Fatal("daily schedule upgrade failed")
	}
	launch("schedule")
	launch("recover-schedules")
	if !strings.Contains(read(openwrt.RootCrontabPath), "7 * * * * /usr/bin/capybara backup-tasks # capybara-backup-tasks-v2") ||
		read("/tmp/cron-events") != "reload\nreload\n" {
		t.Fatal("custom hourly backup changed on restart")
	}
	launch("create-backup-task")
	cron := read(openwrt.RootCrontabPath)
	for range 2 {
		launch("sync-hosts")
		launch("sync-rules")
		launch("sync-proxy-outlets")
		launch("backup-tasks")
		for _, name := range []string{"webdav-hosts.json", "webdav-rules.json", "webdav-proxy-outlets.json", "webdav-tasks.json"} {
			var status struct {
				LastAt int64
				Error  string
			}
			if err := json.Unmarshal([]byte(read(filepath.Join(layout.Data, name))), &status); err != nil || status.LastAt == 0 || status.Error != "" {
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
	queue := filepath.Join(root, layout.Data, "webdav-task-deletions.json")
	if info, err := os.Stat(queue); err != nil || info.Mode() != 0600 {
		t.Fatal("missing private deletion queue", err)
	}
	launch("backup-tasks")
	if _, err := os.Stat(queue); !os.IsNotExist(err) {
		t.Fatal("unexpected deletion queue", err)
	}
	// 任务备份停用后再次调用保持上次结果.
	launch("disable")
	launch("recover-schedules")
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
	// 面板停用时, 独立命令仍须在同一笔变更中保护本机 DoH 引用的分组及订阅.
	mu.Lock()
	files["/proxy-outlets.json"] = `{"version":1,"subscriptions":[],"groups":[]}`
	mu.Unlock()
	checkStandaloneOutletDeletion(t, put, read, launch)
	// 新进程读取外部 UCI 编辑, 只上传受管记录.
	put("/etc/config/dhcp", []byte(strings.ReplaceAll(dhcp, "192.0.2.9", "192.0.2.10")), 0600)
	launch("sync-hosts")
	mu.Lock()
	backup = files["/tasks.json"]
	validHosts := len(files) == 4 && strings.Contains(files["/hosts.json"], "192.0.2.10") && !strings.Contains(files["/hosts.json"], "admin.example")
	mu.Unlock()
	if strings.Contains(backup, "df -h /") || strings.Count(backup, "reboot") != 1 {
		t.Fatal("unexpected backup after deletion", backup)
	}
	if !validHosts {
		t.Fatal("unexpected hosts after standalone sync")
	}
	launch("sync")
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(files["/tasks.json"], "df -h /") || strings.Count(files["/tasks.json"], "reboot") != 1 {
		t.Fatal("manual backup failed", files)
	}
}

func checkStandaloneOutletDeletion(t *testing.T, put func(string, []byte, os.FileMode), read func(string) string, launch func(string)) {
	t.Helper()
	config := read(proxy.Root + "/config.json")
	if !strings.Contains(config, "g0123456789abcdef") || !strings.Contains(config, "https://example.org/sub") {
		t.Fatal("missing synchronized proxy outlets")
	}
	// 保存有效的 DoH 配置快照, 切回直连后再从新进程重试.
	settings := doh.Default()
	settings.Enabled = true
	for _, target := range []string{"g0123456789abcdef", ""} {
		settings.Providers[0].Target = target
		data, err := json.Marshal(struct {
			doh.Config
			Generation string          `json:"generation"`
			Original   json.RawMessage `json:"original"`
		}{settings, openwrt.Revision(settings), json.RawMessage(`{"instance":"main","server":[]}`)})
		if err != nil {
			t.Fatal(err)
		}
		put(layout.DoH+"/config.json", data, 0600)
		if target != "" {
			launch("check-outlet-in-use")
			if read(proxy.Root+"/config.json") != config {
				t.Fatal("changed referenced proxy outlets")
			}
			continue
		}
		launch("sync-proxy-outlets")
		latest := read(proxy.Root + "/config.json")
		if strings.Contains(latest, "g0123456789abcdef") || strings.Contains(latest, "s0123456789abcdef") || !strings.Contains(latest, "work.example") {
			t.Fatal("failed to apply outlet deletion after changing DoH target")
		}
	}
}
