package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"capybara/internal/store"
)

func TestTrafficCronUpgrade(t *testing.T) {
	s := newTestCron(t)
	s.enabled, s.running = true, true
	target := archiveTarget{Path: store.DefaultPath, Dir: testDirectory}
	const other = "1 2 * * * /usr/bin/other\n"
	archive := archiveCommand.line(target.Path)
	sample := sampleCommand.line(target.Path) + "\n" + dnsSampleCommand.line(target.Path)
	if err := os.WriteFile(s.path, []byte(other+archive), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want string, reloads int) {
		t.Helper()
		for range 2 {
			if issue, err := s.ensureTraffic(t.Context(), target, true, ""); err != nil || issue != (ArchiveSchedule{}) {
				t.Fatal(issue, err)
			}
		}
		file, err := readCronFile(s.path)
		if err != nil || file.body != want || len(s.changes) != reloads {
			t.Fatal(file, err, s.changes)
		}
	}
	// 旧版任务表追加 WAN 和 DNS 采样. 配置暂时不可读时保留原任务, 恢复后再决定清理.
	check(other+archive+"\n"+sample+"\n", 1)
	target.Dir, target.PreserveArchive = "", true
	check(other+archive+"\n"+sample+"\n", 1)
	target.PreserveArchive = false
	check(other+sample+"\n", 2)
	target.Dir = testDirectory
	check(other+sample+"\n"+archive+"\n", 3)

	// 转为自管目录后保留管理员编辑的归档任务.
	target.Dir = ""
	edited := other + sample + "\n# " + archive + "\n"
	if err := os.WriteFile(s.path, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	check(edited, 3)
}

func TestTrafficCronInterruptedReload(t *testing.T) {
	s := newTestCron(t)
	s.running, s.enabled = true, true
	target := archiveTarget{Path: store.DefaultPath}
	// 对应已原子替换, 尚未完成重载的现场. 管理员又追加了其它命令.
	body := sampleCommand.line(target.Path) + "\n" + dnsSampleCommand.line(target.Path) + "\n0 1 * * * /usr/bin/other\n"
	if err := os.WriteFile(s.path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installManagedFile(s.trafficMarker(), trafficReload); err != nil {
		t.Fatal(err)
	}
	pending, err := s.ensureTraffic(t.Context(), target, false, "")
	if err != nil || pending.Reason != "apply" || len(s.changes) != 0 {
		t.Fatal("read only", pending, err, s.changes)
	}
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	if issue, err := s.ensureTraffic(t.Context(), target, true, pending.Revision); err != ErrCronStopped || issue != pending {
		t.Fatal("reload", issue, err)
	}
	if found, err := s.trafficPending(); !found || err != nil {
		t.Fatal("lost marker", err)
	}
	for range 2 {
		if issue, err := s.ensureTraffic(t.Context(), target, true, pending.Revision); err != nil || issue != (ArchiveSchedule{}) {
			t.Fatal("retry", issue, err)
		}
	}
	if found, err := s.trafficPending(); found || err != nil || !slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatal("repeated reload", err, s.changes)
	}
	if file, err := readCronFile(s.path); err != nil || file.body != body {
		t.Fatal("clobbered crontab", file, err)
	}
}

func TestTrafficCronCommandTarget(t *testing.T) {
	s := newTestCron(t)
	path := filepath.Join(filepath.Dir(s.path), "sample-traffic archive-traffic.db")
	if err := os.WriteFile(path, []byte("db"), 0600); err != nil {
		t.Fatal(err)
	}
	if !persistentTrafficFS(path) {
		t.Skip("requires a persistent filesystem")
	}
	for _, tc := range []struct {
		body            string
		sample, archive bool
	}{
		{sampleCommand.line(path), true, false},
		{archiveCommand.line(path), false, true},
		{managedTrafficJobs(path), true, true},
		{managedTrafficJobs(path) + sampleCommand.line(path), false, true},
		{managedTrafficJobs(path) + "# " + archiveCommand.line(path), true, false},
		{managedTrafficJobs("/etc/other.db"), false, false},
	} {
		if err := os.WriteFile(s.path, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		for cmd, want := range map[trafficCommand]bool{sampleCommand: tc.sample, archiveCommand: tc.archive} {
			err := cmd.checkTarget(path, s.path)
			if want && err != nil || !want && !errors.Is(err, ErrTrafficConfig) {
				t.Fatal(cmd, tc.body, err)
			}
		}
	}
}

func TestTrafficCronAfterUninstallService(t *testing.T) {
	panel := installedFixture(t)
	s := newTestCron(t)
	s.path = filepath.Join(panel.root, RootCrontabPath)
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		t.Fatal(err)
	}
	target := archiveTarget{Path: store.DefaultPath, Dir: testDirectory}
	if issue, err := s.ensureTraffic(t.Context(), target, true, ""); err != nil || issue != (ArchiveSchedule{}) {
		t.Fatal(issue, err)
	}
	// 卸载面板服务后保留独立执行器和系统任务, 路由器重启后由 cron 重新读取.
	panel.removeService(t)
	if info, err := os.Stat(panel.program); err != nil || info.Mode().Perm()&0111 == 0 {
		t.Fatal("missing executable", err)
	}
	if file, err := readCronFile(s.path); err != nil || file.body != managedTrafficJobs(target.Path) || !s.enabled {
		t.Fatal("scheduled tasks", file, err)
	}
}
