//go:build linux

package openwrt

import (
	"context"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"capybara/internal/layout"
	"capybara/internal/tasks"
)

// 只在 OpenWrt 临时根目录的 BusyBox crond 中运行. 配置通过真实 Change 生成,
// /usr/bin/capybara 替身只转交命令参数给下面的 Worker, 全程使用原始任务表.
func TestTaskNativeCrond(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_CROND") != "1" {
		t.Skip("set CAPYBARA_TEST_CROND=1 on OpenWrt")
	}
	if _, err := os.Stat("/etc/openwrt_release"); err != nil || os.Geteuid() != 0 {
		t.Fatal("requires OpenWrt root")
	}
	root := t.TempDir()
	for _, dir := range []string{"bin", "usr/bin", "lib", "dev", "proc", "tmp", "etc/crontabs", "var/run", "root", layout.DataLink} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(path string, contents []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), contents, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/bin/busybox", "/lib/ld-musl-aarch64.so.1", "/lib/libgcc_s.so.1", "/proc/self/exe"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if path == "/proc/self/exe" {
			path = "/worker.test"
		}
		put(path, data)
	}
	if err := os.Symlink("busybox", filepath.Join(root, "bin/sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ld-musl-aarch64.so.1", filepath.Join(root, "lib/libc.so")); err != nil {
		t.Fatal(err)
	}
	put("/etc/passwd", []byte("root:x:0:0:root:/root:/bin/sh\n"))
	put("/etc/group", []byte("root:x:0:\n"))
	put("/dev/null", nil)
	// 隔离根目录只提供命令替身. 每轮 crond 的重启请求只追加参数到测试文件.
	put("/bin/ubus", []byte("#!/bin/sh\necho \"$@\" >> /tmp/reboots\n"))
	put(layout.Bin, []byte(`#!/bin/sh
export CAPYBARA_CROND_WORKER=1
exec /worker.test -test.run='^TestTaskCrondWorker$' "$@" >>/tmp/report 2>&1
`))

	cron := newTestCron(t)
	cron.path = filepath.Join(root, RootCrontabPath)
	cron.client.timezoneCronPath = cron.path
	probe := cron.client.stat
	cron.client.stat = func(path string) (os.FileInfo, error) {
		switch path {
		case "/bin/sh", "/bin/bash", "/usr/bin/python3", "/bin/ubus", layout.Bin:
			return os.Stat(filepath.Join(root, path))
		}
		return probe(path)
	}
	m := TaskManager{cronManager: cron.cronManager, root: root, clock: func(context.Context) (time.Time, string, error) {
		return time.Now().UTC(), "UTC", nil
	}}
	id, err := m.Change(t.Context(), TaskChange{Timezone: "UTC", Definition: &tasks.Definition{
		Name: "独立调度", Code: "printf test; printf done >&2", Interpreter: "sh", Timeout: 1,
		Plans: []tasks.Plan{{Kind: "cron", Enabled: true, Cron: "* * * * *"}, {Kind: "cron", Enabled: true, Cron: "*/1 * * * *"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	rebootID, err := m.Change(t.Context(), TaskChange{Timezone: "UTC", Definition: &tasks.Definition{
		Name: "重启路由器", Action: tasks.ActionReboot,
		Plans: []tasks.Plan{{Kind: "cron", Enabled: true, Cron: "* * * * *"}, {Kind: "cron", Enabled: true, Cron: "*/1 * * * *"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// 两次启动独立 crond, 每轮让脚本和预设分别触发两条重合计划. 期间没有面板服务.
	for round := 1; round <= 2; round++ {
		runIsolatedCrond(t, root, id, round)
		h := tasks.History{Dir: filepath.Join(root, layout.DataLink)}
		requests, err := os.ReadFile(filepath.Join(root, "/tmp/reboots"))
		if err != nil || string(requests) != strings.Repeat("call system reboot\n", round) {
			t.Fatal("unexpected reboot requests", string(requests), err)
		}
		reboots, err := h.List(rebootID)
		if err != nil || len(reboots) != round || reboots[0].Status != "success" || reboots[0].Trigger != "scheduled" {
			t.Fatal("unexpected reboot runs", reboots, err)
		}
		runs, err := h.List(id)
		if err != nil || len(runs) != 2*round-1 || runs[0].Status != "success" || runs[0].Trigger != "scheduled" {
			t.Fatal("unexpected runs", runs, err)
		}
		if round == 2 && (runs[1].Status != "success" || runs[1].Trigger != "manual") {
			t.Fatal("manual trigger", runs)
		}
		if output, err := h.Output(id, runs[0].ID); err != nil || output != "testdone" {
			t.Fatal("script output", output, err)
		}
		t.Logf("crond round %d: one reboot request, one deduplicated script, %d runs saved", round, len(runs)+len(reboots))
	}
}

func runIsolatedCrond(t *testing.T, root, id string, round int) {
	t.Helper()
	cmd := exec.Command("/proc/self/exe", "-test.run=^TestTaskCrondDaemon$")
	cmd.Env = []string{"CAPYBARA_CROND_ROOT=" + root}
	if round == 2 {
		cmd.Env = append(cmd.Env, "CAPYBARA_TEST_MANUAL="+id)
	}
	// 新的 PID 命名空间确保终止临时 crond 时所有子进程一起退出.
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWPID, Pdeathsig: syscall.SIGKILL}
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	defer func() { cmd.Process.Kill(); <-done }()
	deadline := time.Now().Add(70 * time.Second)
	for {
		report, _ := os.ReadFile(filepath.Join(root, "/tmp/report"))
		if strings.Contains(string(report), "FAIL") || time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(root, "/tmp/crond.log"))
			t.Fatalf("crond failed, worker=%s log=%s", report, log)
		}
		if strings.Count(string(report), "PASS\n") == 4*round {
			return
		}
		select {
		case err := <-done:
			t.Fatal("daemon exited", err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func TestTaskCrondDaemon(t *testing.T) {
	root := os.Getenv("CAPYBARA_CROND_ROOT")
	if root == "" || os.Getpid() != 1 {
		t.Skip("requires isolated child namespace")
	}
	// 仅在子进程的私有挂载命名空间内提供 /proc/self/fd. chroot 隔离 crond
	// 的 PID 文件、日志、任务表和 SQLite 数据, 保留系统服务运行状态.
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("proc", filepath.Join(root, "proc"), "proc", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, ""); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Chroot(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("/"); err != nil {
		t.Fatal(err)
	}
	if id := os.Getenv("CAPYBARA_TEST_MANUAL"); id != "" {
		m := NewTaskManager(New())
		e, err := m.readEntry(layout.DataLink, id)
		if err != nil {
			t.Fatal(err)
		}
		run, err := m.Start(t.Context(), id, e.Revision)
		if err != nil || run.Trigger != "manual" || run.Status != "running" {
			t.Fatal("manual start", run, err)
		}
	}
	t.Fatal(syscall.Exec("/bin/busybox", []string{"busybox", "crond", "-f", "-c", "/etc/crontabs", "-L", "/tmp/crond.log", "-l", "0"},
		[]string{"PATH=/usr/bin:/bin"}))
}

// 手动执行由 /proc/self/exe 派发. 仅在上述隔离子进程中模拟主程序的命令分发.
func TestMain(m *testing.M) {
	if id := os.Getenv("CAPYBARA_TEST_MANUAL"); id != "" && len(os.Args) == 5 &&
		os.Args[1] == "run-task" && os.Args[2] == "manual" && os.Args[3] == id {
		if err := NewTaskManager(New()).Dispatch("manual", id, os.Args[4], os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestTaskCrondWorker(t *testing.T) {
	if os.Getenv("CAPYBARA_CROND_WORKER") != "1" {
		t.Skip("requires crond")
	}
	args := flag.Args()
	if len(args) != 4 || args[0] != "run-task" || args[1] != "scheduled" {
		t.Fatal(args)
	}
	if err := NewTaskManager(New()).Dispatch(args[1], args[2], args[3], io.Discard); err != nil {
		t.Fatal(err)
	}
}
