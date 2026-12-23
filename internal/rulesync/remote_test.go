package rulesync

import (
	"errors"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

func TestLockedSyncRecovery(t *testing.T) {
	for _, method := range []webdav.LockMethod{webdav.LockMove, webdav.LockCopy} {
		t.Run(string(method), func(t *testing.T) { testLockedSyncRecovery(t, method) })
	}
}

func testLockedSyncRecovery(t *testing.T, method webdav.LockMethod) {
	ctx := t.Context()
	d := newDirectory(t)
	d.lockMethod = method
	m, a := d.connect(t)
	j := m.For(false)
	run(t, j, "enable")
	c, _ := m.load()
	s, err := j.state(c)
	if err != nil || s.LockMethod != method || s.Verified != c.Revision || s.Owner != "" || len(d.files) != 1 {
		t.Fatal(s, d.files, err)
	}
	// 内容一致时仅下载, 复用已探测的写入方式.
	transfers := d.transfers
	if err := j.Auto(ctx); err != nil || d.transfers != transfers {
		t.Fatal(d.transfers, err)
	}
	a.rules = []proxy.SyncRule{record("12345678", "first.example", "direct")}
	d.failUnlock = true
	if j.Auto(ctx) == nil {
		t.Fatal("expected cleanup failure")
	}
	s, err = j.state(c)
	lock := "capybara-lock-proxy-rules.json"
	if err != nil || !openwrt.ValidRevision(s.Owner) || !strings.Contains(d.files[lock], s.Owner) ||
		len(s.Upload) != 1 || !strings.Contains(d.files["proxy-rules.json"], "first.example") {
		t.Fatal(s, d.files, err)
	}
	if method == webdav.LockCopy && d.files["capybara-write-proxy-rules.json-"+s.Owner+".json"] != d.files[lock] {
		t.Fatal("missing COPY source during interrupted cleanup", d.files)
	}
	// 清理期间再次中断, 进程重启后用同一标识重试, 保留已提交的上传快照.
	restart := New(m.root, a, a)
	if restart.Recover(ctx) == nil {
		t.Fatal("expected another cleanup failure")
	}
	if interrupted, err := j.state(c); err != nil || interrupted.Owner != s.Owner {
		t.Fatal(interrupted, err)
	}
	d.failUnlock = false
	for range 2 {
		if err := restart.Recover(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s, err = j.state(c)
	if err != nil || s.Owner != "" || len(s.Upload) != 1 || len(d.files) != 1 {
		t.Fatal(s, d.files, err)
	}
	// 首次上传已经生效, 断电期间本机删除的记录应当传播到远端.
	a.rules = []proxy.SyncRule{}
	run(t, restart.For(false), "sync")
	if len(a.rules) != 0 || strings.Contains(d.files["proxy-rules.json"], "first.example") {
		t.Fatal(a.rules, d.files)
	}
}

func TestCopyConcurrentSync(t *testing.T) {
	d := newDirectory(t)
	d.lockMethod = webdav.LockCopy
	m, a := d.connect(t)
	j := m.For(false)
	run(t, j, "enable")
	original, transfers := d.files["proxy-rules.json"], d.transfers
	a.rules = []proxy.SyncRule{record("12345678", "first.example", "direct")}

	// 另一台路由器刚写入暂存文件, 共享锁仍为空. 本次同步只清理自己的标记.
	owner := newRevision()
	competing := "capybara-write-proxy-rules.json-" + owner + ".json"
	marker := `{"owner":"` + owner + `"}`
	d.files[competing] = marker
	if err := j.Auto(t.Context()); err == nil || d.transfers != transfers || d.files["proxy-rules.json"] != original ||
		len(d.files) != 2 || d.files[competing] != marker {
		t.Fatal(d.files, err)
	}

	// 不同资源独立写入. 对方完成规则同步后, 即使还在写域名规则, 本轮也能重试.
	delete(d.files, competing)
	other := "capybara-write-hosts.json-" + owner + ".json"
	d.files[other] = marker
	run(t, j, "sync")
	if !strings.Contains(d.files["proxy-rules.json"], "first.example") || len(d.files) != 2 || d.files[other] != marker {
		t.Fatal(d.files)
	}
}

func TestMoveDisableAndRetarget(t *testing.T) {
	ctx := t.Context()
	d := newDirectory(t)
	d.lockMethod = webdav.LockMove
	m, a := d.connect(t)
	j := m.For(true)
	cfg := webdav.Config{Address: d.url, Username: "user", Password: "old"}
	c, _ := m.load()
	if _, err := m.Configure(ctx, "save", c.Revision, cfg); err != nil {
		t.Fatal(err)
	}
	a.hosts = []openwrt.Host{{Name: "test.lan", IP: "192.0.2.1"}}
	run(t, j, "enable")
	c, _ = m.load()
	s, _ := j.state(c)
	s.Owner, s.Upload = newRevision(), s.Base
	if err := j.save(s); err != nil {
		t.Fatal(err)
	}
	d.files["capybara-lock-hosts.json"] = `{"owner":"` + s.Owner + `"}`
	d.offline = true
	work, err := j.Start(ctx, Command{Action: "disable", Revision: status(t, j).Revision})
	if err != nil || work == nil || j.Enabled() || work(ctx) == nil {
		t.Fatal(err)
	}
	other := webdav.Config{Address: newDirectory(t).url}
	if _, err := m.Configure(ctx, "save", c.Revision, other); err == nil {
		t.Fatal("lost pending cleanup when changing directory")
	}
	if _, err := m.Configure(ctx, "clear", c.Revision, webdav.Config{}); err == nil {
		t.Fatal("lost pending cleanup when clearing")
	}
	// 原账号更换密码后, 即使计划已停用也能用新密码清理旧锁.
	d.offline, d.password = false, "new"
	cfg.Password = "new"
	if m.Recover(ctx) == nil {
		t.Fatal("expected old password to fail")
	}
	next, err := m.Configure(ctx, "save", c.Revision, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(ctx, "save", next.Revision, other); err != nil || len(d.files) != 1 || !strings.Contains(d.files["hosts.json"], "test.lan") {
		t.Fatal(d.files, err)
	}
	if _, err := m.Configure(ctx, "clear", c.Revision, webdav.Config{}); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
}

func TestLegacyMoveState(t *testing.T) {
	d := newDirectory(t)
	d.lockMethod = webdav.LockCopy
	m, _ := d.connect(t)
	j := m.For(false)
	c, _ := m.load()
	owner := newRevision()
	d.files["capybara-lock-proxy-rules.json"] = `{"owner":"` + owner + `"}`
	if err := m.write(j.file(), map[string]any{
		"endpoint": c.Endpoint, "verified": c.Revision, "useMove": true, "owner": owner,
	}); err != nil {
		t.Fatal(err)
	}
	// 升级后先按原来的标识清理写锁, 首次同步再检测服务端当前支持的方式.
	if err := m.RecoverOnStart(t.Context()); err != nil || len(d.files) != 0 {
		t.Fatal(d.files, err)
	}
	s, err := j.state(c)
	if err != nil || s.Owner != "" || s.LockMethod != webdav.LockMove || s.Verified != "" {
		t.Fatal(s, err)
	}
	run(t, j, "enable")
	s, err = j.state(c)
	if err != nil || s.LockMethod != webdav.LockCopy || s.Verified != c.Revision || len(d.files) != 1 {
		t.Fatal(s, d.files, err)
	}
}

func TestInvalidLockState(t *testing.T) {
	m, _ := newDirectory(t).connect(t)
	j := m.For(false)
	c, _ := m.load()
	for _, record := range []map[string]any{
		{"lockMethod": "DELETE"},
		{"useMove": true, "lockMethod": "COPY"},
		{"owner": newRevision()},
		{"lockMethod": "COPY", "owner": "invalid"},
	} {
		record["endpoint"] = c.Endpoint
		if err := m.write(j.file(), record); err != nil {
			t.Fatal(err)
		}
		if _, err := j.state(c); !errors.Is(err, ErrStorage) {
			t.Fatal(record, err)
		}
	}
}
