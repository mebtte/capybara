package rulesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

const remoteOutlets = "proxy-outlets.json"

type outletDevice struct {
	*device
	data       proxy.SyncOutlets
	applied    int
	referenced bool
}

func (d *outletDevice) ProxyOutletSyncSchedule(context.Context) (openwrt.RuleSyncSchedule, error) {
	return d.schedule("sync-proxy-outlets"), nil
}
func (d *outletDevice) ProxyOutletSyncEnabled() (bool, error) {
	return d.plans["sync-proxy-outlets"].Enabled, nil
}
func (d *outletDevice) ReadOutlets() (proxy.SyncOutlets, error) { return d.data, nil }
func (d *outletDevice) ApplyOutlets(_ context.Context, revision string, data proxy.SyncOutlets) error {
	if revision != openwrt.Revision(outletValues(outletRows(d.data))) {
		return proxy.ErrChanged
	}
	if d.referenced {
		return proxy.ErrReferenced
	}
	d.applied++
	d.data = data
	return nil
}

func (dir *directory) outletRouter(t *testing.T) (Job, *outletDevice) {
	m, dev := dir.connect(t)
	d := &outletDevice{device: dev}
	return New(m.root, d, d).Job(webdav.ProxyOutlets), d
}

func outletsForTest(n int) proxy.SyncOutlets {
	rows := outletValues(nil)
	for i := 1; i <= n; i++ {
		sub := proxy.SyncSubscription{
			ID: fmt.Sprintf("s%016x", i), Name: fmt.Sprintf("来源 %d", i),
			URL: fmt.Sprintf("https://user:secret@sub.example/%d?token=private", i), AutoUpdate: true, UpdateHours: 12,
		}
		rows.Subscriptions = append(rows.Subscriptions, sub)
		rows.Groups = append(rows.Groups, proxy.SyncGroup{
			ID: fmt.Sprintf("g%016x", i), Name: fmt.Sprintf("分组 %d", i), Strategy: "fallback",
			Members: []proxy.Member{{Subscription: sub.ID, All: true}},
		})
	}
	return rows
}

func TestOutletSyncRouters(t *testing.T) {
	for _, lock := range []webdav.LockMethod{"", webdav.LockMove, webdav.LockCopy} {
		dir := newDirectory(t)
		dir.lockMethod = lock
		left, a := dir.outletRouter(t)
		right, b := dir.outletRouter(t)
		a.data = outletsForTest(2)
		a.data.Groups[0].Members = append(a.data.Groups[0].Members, proxy.Member{Subscription: a.data.Subscriptions[1].ID, Node: "东京"})
		run(t, left, "enable")
		s := run(t, right, "sync")
		if s.Enabled || s.LastAt == 0 || !reflect.DeepEqual(a.data, b.data) || len(dir.files) != 1 ||
			!strings.Contains(dir.files[remoteOutlets], "user:secret") {
			t.Fatal("首次同步", s)
		}
		run(t, right, "sync")
		if b.applied != 1 {
			t.Fatal("重复执行修改了相同配置")
		}
		a.data.Subscriptions[0].Name = "新订阅"
		slices.Reverse(a.data.Groups)
		b.data.Groups[0].Strategy = "url-test"
		slices.Reverse(b.data.Groups[0].Members)
		slices.Reverse(b.data.Subscriptions)
		if err := left.Auto(t.Context()); err != nil {
			t.Fatal(err)
		}
		run(t, right, "sync")
		run(t, left, "sync")
		if !reflect.DeepEqual(a.data, b.data) || a.data.Subscriptions[1].Name != "新订阅" ||
			a.data.Groups[1].Strategy != "url-test" || a.data.Groups[1].Members[0].Node != "东京" {
			t.Fatal("独立修改和排序未合并")
		}
		// 删除整个集合时, 设备等本机引用会阻止整笔变更. 新进程可在解除引用后重试.
		b.data = outletsForTest(0)
		run(t, right, "sync")
		a.referenced = true
		if err := left.Auto(t.Context()); err == nil || !strings.Contains(status(t, left).Error, "出口") || len(a.data.Groups) != 2 {
			t.Fatal("引用保护失败", err)
		}
		a.referenced = false
		restart := New(left.root, a, a).Job(webdav.ProxyOutlets)
		run(t, restart, "sync")
		if !reflect.DeepEqual(a.data, b.data) {
			t.Fatal("重试未应用删除")
		}
	}
}

func TestOutletConflictReview(t *testing.T) {
	dir := newDirectory(t)
	left, a := dir.outletRouter(t)
	right, b := dir.outletRouter(t)
	a.data = outletsForTest(3)
	run(t, left, "sync")
	run(t, right, "sync")
	a.data.Subscriptions[0].URL += "-left"
	b.data.Subscriptions[0].URL += "-right"
	a.data.Groups[0].Strategy = "url-test"
	b.data.Groups[0].Members = []proxy.Member{{Subscription: b.data.Subscriptions[1].ID, Node: "本机节点"}}
	for _, d := range []*outletDevice{a, b} {
		i := 1
		if d == b {
			i = 2
		}
		subs, groups := d.data.Subscriptions, d.data.Groups
		subs[0], subs[i] = subs[i], subs[0]
		groups[0], groups[i] = groups[i], groups[0]
	}
	run(t, left, "sync")
	s := run(t, right, "sync")
	raw, err := json.Marshal(s)
	if err != nil || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "private") ||
		strings.Contains(string(raw), "sub.example") || len(s.Conflicts) != 4 {
		t.Fatal("冲突数量或地址脱敏错误", err)
	}
	if s.Conflicts[0].Local.Order[0].ID[0] != 's' || s.Conflicts[1].Local.Order[0].ID[0] != 'g' ||
		s.Conflicts[2].Local.ProxySubscription.AddressRevision == s.Conflicts[2].Remote.ProxySubscription.AddressRevision ||
		s.Conflicts[3].Local.ProxyGroup.Members[0].SubscriptionName != "来源 2" {
		t.Fatal(s)
	}
	resolve := func(s Status) error {
		choices := map[string]string{}
		for _, c := range s.Conflicts {
			choices[c.ID] = "remote"
		}
		work, err := right.Start(t.Context(), Command{Action: "resolve", Revision: s.Revision, Choices: choices})
		if err != nil {
			return err
		}
		return work(t.Context())
	}
	a.data.Subscriptions[1].URL += "-later"
	run(t, left, "sync")
	if err := resolve(s); !errors.Is(err, ErrChanged) || !strings.HasSuffix(b.data.Subscriptions[2].URL, "-right") {
		t.Fatal("已过期的确认", err)
	}
	if err := resolve(status(t, right)); err != nil || !reflect.DeepEqual(a.data, b.data) {
		t.Fatal("重新确认", err)
	}
}
