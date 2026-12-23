package rulesync

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

func record(id, value, mode string) proxy.SyncRule {
	return proxy.SyncRule{ID: id, RuleEntry: proxy.RuleEntry{Value: value, Mode: mode}}
}

func TestTwoRoutersAndOfflineDelete(t *testing.T) {
	d := newDirectory(t)
	m, a := d.connect(t)
	n, b := d.connect(t)
	left, right := m.For(false), n.For(false)
	x := record("aa001122", "x.example", "direct")
	x.Remark = "工作"
	y := record("bb001122", "y.example", "proxy")
	a.rules = []proxy.SyncRule{x}
	b.rules = []proxy.SyncRule{y}
	run(t, left, "enable")
	run(t, right, "enable")
	if err := left.Auto(t.Context()); err != nil || !slices.Equal(a.rules, []proxy.SyncRule{x, y}) {
		t.Fatal(a.rules, err)
	}
	if !slices.Contains(b.rules, x) || len(d.files) != 1 || strings.Contains(d.files["proxy-rules.json"], "password") {
		t.Fatal(b.rules, d.files)
	}
	d.offline = true
	a.rules = []proxy.SyncRule{y}
	if err := left.Auto(t.Context()); err == nil || status(t, left).Error == "" {
		t.Fatal(err)
	}
	d.offline = false
	b.rules[slices.Index(b.rules, y)].Value = "renamed.example"
	run(t, right, "sync")
	// 重新创建执行器, 从落盘的基线合并离线删除和远端改名.
	restart := New(m.root, a, a).For(false)
	if err := restart.Auto(t.Context()); err != nil {
		t.Fatal(err)
	}
	run(t, right, "sync")
	if !slices.Equal(a.rules, b.rules) || len(a.rules) != 1 || a.rules[0].Value != "renamed.example" || status(t, left).Error != "" {
		t.Fatal(a.rules, b.rules)
	}
	run(t, left, "disable")
	old := d.files["proxy-rules.json"]
	a.rules = []proxy.SyncRule{}
	if err := left.Auto(t.Context()); err != nil || d.files["proxy-rules.json"] != old {
		t.Fatal(err)
	}
}

func TestConflictingDeleteRecheck(t *testing.T) {
	d := newDirectory(t)
	m, a := d.connect(t)
	n, b := d.connect(t)
	left, right := m.For(false), n.For(false)
	a.rules = []proxy.SyncRule{record("aa001122", "x.example", "direct")}
	run(t, left, "enable")
	run(t, right, "enable")
	a.rules = []proxy.SyncRule{}
	b.rules[0].Mode = "proxy"
	run(t, right, "sync")
	st := run(t, left, "sync")
	if len(st.Conflicts) != 1 || st.Conflicts[0].Local != nil || st.Conflicts[0].Remote.Mode != "proxy" {
		t.Fatal(st)
	}
	resolve := func(s Status, pick string) error {
		work, err := left.Start(t.Context(), Command{Action: "resolve", Revision: s.Revision, Choices: map[string]string{s.Conflicts[0].ID: pick}})
		if err != nil {
			return err
		}
		return work(t.Context())
	}
	b.rules[0].Remark = "新备注"
	run(t, right, "sync")
	if err := resolve(st, "local"); err != ErrChanged {
		t.Fatal(err)
	}
	if !strings.Contains(d.files["proxy-rules.json"], "新备注") {
		t.Fatal("过期确认覆盖了远端")
	}
	st = run(t, left, "sync")
	if err := resolve(st, "remote"); err != nil || !slices.Equal(a.rules, b.rules) {
		t.Fatal(err, a.rules, b.rules)
	}
	if err := resolve(st, "local"); err != ErrChanged {
		t.Fatal(err)
	}
}

func TestConcurrentCreateAndFileSafety(t *testing.T) {
	d := newDirectory(t)
	m, a := d.connect(t)
	j := m.For(false)
	a.rules = []proxy.SyncRule{record("aa001122", "x.example", "direct")}
	d.competing = `{"version":1,"rules":[{"id":"bb001122","value":"y.example","mode":"proxy"}]}`
	s := run(t, j, "enable")
	if s.LastAt == 0 || len(a.rules) != 2 || !strings.Contains(d.files["proxy-rules.json"], "x.example") {
		t.Fatal(s, a.rules)
	}
	for _, bad := range []string{`{"version":2,"rules":[]}`, `{"version":1,"rules":null}`, `{"version":1,"rules":[],"rules":[]}`, `{"version":1,"rules":[{"id":"abcde000","mode":"proxy","value":"a,b"}]}`, `{"version":1,"hosts":[]}`} {
		d.files["proxy-rules.json"] = bad
		if err := j.Auto(t.Context()); err == nil || len(a.rules) != 2 || d.files["proxy-rules.json"] != bad {
			t.Fatal(err, bad)
		}
	}
	delete(d.files, "proxy-rules.json")
	if !run(t, j, "sync").Missing || len(d.files) != 0 {
		t.Fatal(d.files)
	}
	if run(t, j, "restore").Missing || len(d.files) != 1 {
		t.Fatal(d.files)
	}
	d.files["proxy-rules.json"] = `{"version":1,"rules":[]}`
	run(t, j, "sync")
	if len(a.rules) != 0 {
		t.Fatal("合法空列表未生效")
	}
}

func TestIndependentHostsAndLocks(t *testing.T) {
	d := newDirectory(t)
	m, a := d.connect(t)
	n, b := d.connect(t)
	left, right := m.For(true), n.For(true)
	v4 := openwrt.Host{Name: "docs.lan", IP: "192.0.2.2"}
	v6 := openwrt.Host{Name: "docs.lan", IP: "2001:db8::2"}
	a.hosts = []openwrt.Host{v4}
	b.hosts = []openwrt.Host{v6}
	unlock, err := m.For(false).lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.For(false).lock(); err != ErrBusy {
		t.Fatal(err)
	}
	run(t, left, "enable")
	unlock()
	run(t, right, "enable")
	if len(b.hosts) != 2 || len(d.files) != 1 || !strings.Contains(d.files["hosts.json"], "docs.lan") {
		t.Fatal(b.hosts, d.files)
	}
	a.hosts[0].IP = "192.0.2.5"
	run(t, left, "sync")
	b.hosts[1].IP = "192.0.2.6"
	st := run(t, right, "sync")
	if len(st.Conflicts) != 1 || st.Conflicts[0].Base.IP != v4.IP {
		t.Fatal(st)
	}
	work, err := right.Start(t.Context(), Command{Action: "resolve", Revision: st.Revision, Choices: map[string]string{st.Conflicts[0].ID: "local"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = work(t.Context()); err != nil {
		t.Fatal(err)
	}
	run(t, left, "sync")
	if a.hosts[0].IP != "192.0.2.6" || !slices.Contains(a.hosts, v6) {
		t.Fatal(a.hosts)
	}
}

func TestInterruptedHostsAndRetarget(t *testing.T) {
	d := newDirectory(t)
	m, a := d.connect(t)
	j := m.For(true)
	h := openwrt.Host{Name: "docs.lan", IP: "192.0.2.1"}
	before := openwrt.HostsRevision(a.hosts)
	run(t, j, "enable")
	c, _ := m.load()
	s, _ := j.state(c)
	rows := []item{hostItem(h)}
	s.Pending = &pending{before, rows, rows}
	if err := j.save(s); err != nil {
		t.Fatal(err)
	}
	// UCI 已写入, 重载和恢复都被中断. 恢复成功后只补一次重载.
	a.hosts = []openwrt.Host{h}
	a.hostError = errors.New("busy")
	if m.Recover(t.Context()) == nil {
		t.Fatal("未保留中断状态")
	}
	a.hostError = nil
	for range 2 {
		if err := m.Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	current, _ := j.state(c)
	if current.Pending != nil || a.reloads != 1 || !j.equalRules(current.Base, rows) {
		t.Fatal(current, a.reloads)
	}
	newDir := newDirectory(t)
	if _, err := m.Configure(t.Context(), "save", c.Revision, webdav.Config{Address: newDir.url}); err != nil {
		t.Fatal(err)
	}
	if err := j.Auto(t.Context()); err != nil || !strings.Contains(newDir.files["hosts.json"], h.Name) {
		t.Fatal(err, newDir.files)
	}
}
