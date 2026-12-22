package rulesync

import (
	"errors"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

func TestMoveSyncRecovery(t *testing.T) {
	ctx := t.Context()
	d := newDirectory(t)
	d.move = true
	m, a := d.connect(t)
	j := m.For(false)
	run(t, j, "enable")
	c, _ := m.load()
	s, err := j.state(c)
	if err != nil || !s.UseMove || s.Verified != c.Revision || s.Owner != "" || len(d.files) != 1 {
		t.Fatal(s, d.files, err)
	}
	// 内容一致时仅下载, 复用已探测的写入方式.
	moves := d.moves
	if err := j.Auto(ctx); err != nil || d.moves != moves {
		t.Fatal(d.moves, err)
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

func TestMoveDisableAndRetarget(t *testing.T) {
	ctx := t.Context()
	d := newDirectory(t)
	d.move = true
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
