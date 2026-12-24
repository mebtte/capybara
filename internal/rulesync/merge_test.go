package rulesync

import (
	"slices"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

func TestIndependentIDsAndRenames(t *testing.T) {
	j := Job{}
	x := item{ID: "12345678", Entry: Entry{Value: "a.example", Mode: "direct"}}
	y := item{ID: "88888888", Entry: x.Entry}
	merged, conflicts, err := j.merge(nil, []item{x}, []item{y}, nil, false)
	if err != nil || len(conflicts) > 0 || !slices.Equal(merged, []item{y}) {
		t.Fatal(merged, conflicts, err)
	}
	y.Mode = "proxy"
	_, conflicts, err = j.merge(nil, []item{x}, []item{y}, nil, false)
	if err != nil || len(conflicts) != 1 {
		t.Fatal(conflicts, err)
	}
	merged, _, err = j.merge(nil, []item{x}, []item{y}, map[string]string{conflicts[0].ID: "local"}, false)
	if err != nil || len(merged) != 1 || merged[0].Entry != x.Entry || merged[0].ID != y.ID {
		t.Fatal(merged, err)
	}
	// 两个旧 ID 在不同端分别改到同一地址. 选择一方后仍应保留另一条原记录.
	y.Value = "b.example"
	y.Mode = x.Mode
	left, right := x, y
	left.Value, right.Value = "same.example", "same.example"
	base, local, remote := []item{x, y}, []item{left, y}, []item{x, right}
	_, conflicts, err = j.merge(base, local, remote, nil, false)
	if err != nil || len(conflicts) != 2 {
		t.Fatal(conflicts, err)
	}
	picks := map[string]string{conflicts[0].ID: "local", conflicts[1].ID: "remote"}
	if _, _, err := j.merge(base, local, remote, picks, false); err == nil {
		t.Fatal("接受了重复地址")
	}
	picks[conflicts[1].ID] = "local"
	merged, _, err = j.merge(base, local, remote, picks, false)
	if err != nil || !slices.Equal(merged, local) {
		t.Fatal(merged, err)
	}
}

func TestMissingLocalAndInterruptedUpload(t *testing.T) {
	j := Job{}
	x := item{ID: "12345678", Entry: Entry{Value: "a.example", Mode: "direct"}}
	remote := []item{x}
	s := saved{Base: remote}
	if next, err := j.compare(&s, Command{}, nil, "", remote, "tag"); err == nil || next != nil {
		t.Fatal("丢失的配置被当作清空")
	}
	next, err := j.compare(&s, Command{}, []item{}, "", remote, "tag")
	if err != nil || next == nil || len(next) != 0 {
		t.Fatal(next, err)
	}
	// 上次上传成功后断电, 用户随后删除了该条目. 确认已上传的版本后传播删除.
	s = saved{Upload: remote}
	next, err = j.compare(&s, Command{}, []item{}, "", remote, "tag")
	if err != nil || next == nil || len(next) != 0 || s.Upload != nil {
		t.Fatal(next, err)
	}
	other := x
	other.Remark = "服务器改动"
	s = saved{Upload: remote}
	next, err = j.compare(&s, Command{}, []item{}, "", []item{other}, "tag")
	if err != nil || next != nil || s.Conflict == nil || len(s.Conflict.Conflicts) != 1 {
		t.Fatal(next, err)
	}
}

func TestAdminEditDuringRecovery(t *testing.T) {
	d := newDirectory(t)
	m, a := d.connect(t)
	j := m.For(true)
	run(t, j, "enable")
	c, _ := m.load()
	s, _ := j.state(c)
	target := []item{hostItem(openwrt.Host{Name: "x.lan", IP: "192.0.2.1"})}
	s.Pending = &pending{openwrt.HostsRevision(a.hosts), target, target}
	if err := j.save(s); err != nil {
		t.Fatal(err)
	}
	bytes, err := j.encode(target)
	if err != nil {
		t.Fatal(err)
	}
	d.files["hosts.json"] = string(bytes)
	a.hosts = []openwrt.Host{{Name: "y.lan", IP: "192.0.2.2"}}
	if err := m.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	st := run(t, j, "sync")
	if len(st.Conflicts) != 2 || a.reloads != 0 || d.files["hosts.json"] != string(bytes) {
		t.Fatal(st)
	}
}

func TestRejectMixedAndNullFields(t *testing.T) {
	j := Job{}
	for _, bad := range []string{
		`{"version":1,"rules":[{"id":"12345678","value":"x.example","mode":"direct","remark":null}]}`,
		`{"version":1,"rules":[{"id":"12345678","value":"x.example","mode":"direct","ip":"192.0.2.3"}]}`,
		`{"version":1,"rules":[],"hosts":[]}`,
		`{"version":1,"rules":[{"id":"12345678","value":"x.example","mode":"direct","mode":"proxy"}]}`,
	} {
		if _, err := j.decode([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	j.resource = webdav.Hosts
	if _, err := j.decode([]byte(`{"version":1,"hosts":[{"name":"x.lan","ip":"192.0.2.2"},{"name":"x.lan","ip":"192.0.2.3"}]}`)); err == nil {
		t.Fatal("重复的 IPv4 映射")
	}
}
