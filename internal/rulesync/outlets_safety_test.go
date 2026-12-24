package rulesync

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

func TestOutletMergeRelatedChanges(t *testing.T) {
	j := Job{resource: webdav.ProxyOutlets}
	// 一端移除未使用的订阅, 另一端同时新建引用该订阅的分组.
	base := outletsForTest(1)
	base.Groups = []proxy.SyncGroup{}
	left, right := outletsForTest(0), outletsForTest(1)
	check := func(base, left, right []item) {
		t.Helper()
		_, conflicts, err := j.merge(base, left, right, nil, false)
		if err != nil || len(conflicts) != 2 {
			t.Fatal("关联冲突", conflicts, err)
		}
		// 保留双方新增的出口, 同时接受原订阅的删除. 顺序由各自的标签列表决定.
		choices := map[string]string{}
		for _, c := range conflicts {
			choices[c.ID] = "local"
			if c.Base == nil && c.Local == nil {
				choices[c.ID] = "remote"
			}
		}
		if _, _, err := j.merge(base, left, right, choices, false); err == nil {
			t.Fatal("接受了关联错误的选择")
		}
		for _, pick := range []string{"local", "remote"} {
			for id := range choices {
				choices[id] = pick
			}
			got, _, err := j.merge(base, left, right, choices, false)
			want := left
			if pick == "remote" {
				want = right
			}
			if err != nil || !j.equalRules(got, want) {
				t.Fatal("选择关联记录", pick, err)
			}
		}
	}
	check(outletRows(base), outletRows(left), outletRows(right))
	// 各自新建同名出口, 本机现有的设备引用要求保留稳定 ID.
	right = outletsForTest(2)
	right.Groups = []proxy.SyncGroup{}
	right.Subscriptions = right.Subscriptions[1:]
	right.Subscriptions[0].Name = base.Subscriptions[0].Name
	check(nil, outletRows(base), outletRows(right))
}

func TestOutletFormatSafety(t *testing.T) {
	j := Job{resource: webdav.ProxyOutlets}
	rows := outletRows(outletsForTest(1))
	data, err := j.encode(rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{`"version":1`, `"version":2`}, {`"groups"`, `"unknown"`}, {`"version":1`, `"version":1,"subscriptions":[]`},
		{`"autoUpdate":true`, `"autoUpdate":null`}, {`"updateHours":12`, `"updateHours":0`},
		{`"all":true`, `"all":null`}, {`"all":true`, `"all":true,"node":"x"`},
		{`"all":true`, `"all":true,"all":true`}, {`"all":true`, `"node":""`},
		{`"name":"来源 1"`, `"name":"来源 1","nodes":[]`}, {`"strategy":"fallback"`, `"current":"x","strategy":"fallback"`},
		{`"subscription":"s0000000000000001"`, `"subscription":"s1111111111111111"`},
	} {
		if _, err := j.decode([]byte(strings.Replace(string(data), tc[0], tc[1], 1))); err == nil {
			t.Error(tc)
		}
	}
	// 旧规则资源也只能上传自己的字段.
	if _, err := (Job{}).decode(data); err == nil {
		t.Fatal("接受了其它资源文件")
	}
	for _, raw := range []string{`{"version":1,"subscriptions":[]}`, `{"version":1,"subscriptions":null,"groups":[]}`, `{"version":1,"subscriptions":[],"groups":null}`} {
		if _, err := j.decode([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestOutletStateRecovery(t *testing.T) {
	dir := newDirectory(t)
	j, a := dir.outletRouter(t)
	a.data = outletsForTest(2)
	run(t, j, "enable")
	c, _ := j.load()
	s, err := j.state(c)
	if err != nil {
		t.Fatal(err)
	}
	before := openwrt.Revision(a.data)
	a.data.Groups[1].Name = "已提交"
	target := outletRows(a.data)
	s.Pending = &pending{Before: before, Target: target, Remote: target}
	if err := j.save(s); err != nil {
		t.Fatal(err)
	}
	restart := New(j.root, a, a)
	for range 2 {
		if err := restart.Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	after, err := j.state(c)
	if err != nil || after.Pending != nil || !j.equalRules(after.Base, target) || a.applied != 0 {
		t.Fatal("已提交版本的恢复", err)
	}
	// 保护完整配置文件丢失, 并在停用后允许手动重建远端.
	a.data = proxy.SyncOutlets{}
	original := dir.files[remoteOutlets]
	if err := j.Auto(t.Context()); err == nil || dir.files[remoteOutlets] != original {
		t.Fatal("将缺失配置作为删除传播", err)
	}
	a.data = outletValues(target)
	delete(dir.files, remoteOutlets)
	run(t, j, "disable")
	if !run(t, j, "sync").Missing || run(t, j, "restore").Missing {
		t.Fatal("远端丢失恢复")
	}
	restored, err := j.decode([]byte(dir.files[remoteOutlets]))
	if err != nil || !reflect.DeepEqual(outletValues(restored), a.data) {
		t.Fatal("恢复结果", err)
	}
}

func TestOutletEndpointAndLocks(t *testing.T) {
	dir := newDirectory(t)
	j, a := dir.outletRouter(t)
	a.data = outletsForTest(1)
	run(t, j, "enable")
	prev, _ := j.Settings()
	save := func() error {
		_, err := j.Configure(t.Context(), "save", prev.Revision, webdav.Config{Address: dir.url + "other/"})
		return err
	}
	if err := save(); err == nil {
		t.Fatal("自动同步开启时应先确认目标")
	}
	run(t, j, "disable")
	release, err := j.lock()
	if err != nil {
		t.Fatal(err)
	}
	err = save()
	release()
	if !errors.Is(err, ErrBusy) {
		t.Fatal("未锁定连接", err)
	}
	if err := save(); err != nil || status(t, j).LastAt != 0 {
		t.Fatal("更换目标", err)
	}
}

func TestOutletConcurrentCreate(t *testing.T) {
	dir := newDirectory(t)
	j, a := dir.outletRouter(t)
	a.data = outletsForTest(1)
	other := outletsForTest(2)
	other.Subscriptions = other.Subscriptions[1:]
	other.Groups = other.Groups[1:]
	raw, err := j.encode(outletRows(other))
	if err != nil {
		t.Fatal(err)
	}
	// 另一台路由器在第一次条件写之前创建文件, 重新读取后要同时保留两套有效的引用.
	dir.competing = string(raw)
	run(t, j, "enable")
	rows, err := j.decode([]byte(dir.files[remoteOutlets]))
	if err != nil || !reflect.DeepEqual(outletValues(rows), a.data) || len(a.data.Groups) != 2 ||
		a.data.Groups[0].ID != other.Groups[0].ID || len(dir.files) != 1 {
		t.Fatal("并发创建后未合并两端数据", err)
	}
	previous := openwrt.Revision(a.data)
	dir.files[remoteOutlets] = `{"version":1,"subscriptions":[],"groups":null}`
	if err := j.Auto(t.Context()); err == nil || openwrt.Revision(a.data) != previous {
		t.Fatal("损坏的远端记录影响本机配置", err)
	}
}
