package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"capybara/internal/openwrt"
)

func outletFixture() SyncOutlets {
	const a, b = "s0000000000000001", "s0000000000000002"
	return SyncOutlets{
		Subscriptions: []SyncSubscription{
			{ID: a, Name: "A", URL: "https://user:password@example.com/a?token=private", AutoUpdate: true, UpdateHours: 12},
			{ID: b, Name: "B", URL: "https://example.com/b"},
		},
		Groups: []SyncGroup{
			{ID: "g0000000000000001", Name: "首选", Strategy: "fallback", Members: []Member{{Subscription: b, All: true}, {Subscription: a, Node: "香港"}}},
			{ID: "g0000000000000002", Name: "备用", Strategy: "url-test", Members: []Member{}},
		},
	}
}

func readOutlets(t *testing.T, m *Manager) SyncOutlets {
	t.Helper()
	rows, err := m.ReadOutlets()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestValidateSyncOutlets(t *testing.T) {
	if err := ValidateSyncOutlets(outletFixture()); err != nil {
		t.Fatal(err)
	}
	for i, mutate := range []func(*SyncOutlets){
		func(r *SyncOutlets) { r.Subscriptions = nil },
		func(r *SyncOutlets) { r.Groups = nil },
		func(r *SyncOutlets) { r.Subscriptions[1].ID = r.Subscriptions[0].ID },
		func(r *SyncOutlets) { r.Groups[1].ID = r.Groups[0].ID },
		func(r *SyncOutlets) { r.Groups[0].ID = "s0000000000000003" },
		func(r *SyncOutlets) { r.Subscriptions[0].ID = "s0" },
		func(r *SyncOutlets) { r.Groups[1].Name = "a" },
		func(r *SyncOutlets) { r.Subscriptions[0].Name = " test" },
		func(r *SyncOutlets) { r.Subscriptions[0].URL = "https://user@example.com/private" },
		func(r *SyncOutlets) { r.Subscriptions[0].UpdateHours = 2 },
		func(r *SyncOutlets) { r.Subscriptions[1].AutoUpdate = true },
		func(r *SyncOutlets) { r.Groups[0].Strategy = "select" },
		func(r *SyncOutlets) { r.Groups[0].Members = nil },
		func(r *SyncOutlets) { r.Groups[0].Members[0].Subscription = "s0000000000000003" },
		func(r *SyncOutlets) { r.Groups[0].Members[0].Node = "test" },
		func(r *SyncOutlets) { r.Groups[0].Members[1].Subscription = r.Subscriptions[1].ID },
	} {
		rows := outletFixture()
		mutate(&rows)
		if err := ValidateSyncOutlets(rows); !errors.Is(err, ErrInvalid) {
			t.Fatal(i, err)
		}
	}
}

func TestSyncOutletsRevisionAndScope(t *testing.T) {
	m := isolated(t)
	if rows := readOutlets(t, m); rows.Subscriptions != nil || rows.Groups != nil {
		t.Fatal("缺失的配置文件应返回零值")
	}
	empty := SyncOutlets{[]SyncSubscription{}, []SyncGroup{}}
	rows := outletFixture()
	if err := m.ApplyOutlets(t.Context(), openwrt.Revision(empty), rows); err != nil || !reflect.DeepEqual(readOutlets(t, m), rows) {
		t.Fatal("首次导入", err)
	}
	s := snapshotState(t, m)
	if data, err := json.Marshal(s); err != nil || bytes.Contains(data, []byte("password")) || bytes.Contains(data, []byte("private")) {
		t.Fatal("请检查订阅凭据脱敏")
	}
	// 同步期间设备和分流规则可独立保存. 本机改名后要求按最新快照重新确认.
	submit(t, m, Command{Action: "device", MAC: "02:11:22:33:44:55", Mode: "global", Target: rows.Groups[0].ID})
	submit(t, m, Command{Action: "rule", Revision: s.Rules.Revision, Mode: "direct", Value: "example.org"})
	rev := openwrt.Revision(rows)
	rows.Groups[1].Name = "远端"
	if err := m.ApplyOutlets(t.Context(), rev, rows); err != nil {
		t.Fatal(err)
	}
	s = snapshotState(t, m)
	if len(s.Devices) != 1 || s.Devices[0].Target != rows.Groups[0].ID || !slices.Equal(s.Rules.Direct, []string{"example.org"}) {
		t.Fatal("设备和分流规则应保持原值")
	}
	rev = openwrt.Revision(rows)
	submit(t, m, Command{Action: "subscription", Name: "本机", ID: s.Subscriptions[0].ID, Revision: s.Subscriptions[0].Revision})
	if err := m.ApplyOutlets(t.Context(), rev, rows); !errors.Is(err, ErrChanged) {
		t.Fatal("旧快照应要求重新确认", err)
	}
	rev = openwrt.Revision(readOutlets(t, m))
	if err := m.ApplyOutlets(t.Context(), rev, rows); err != nil || !reflect.DeepEqual(readOutlets(t, m), rows) {
		t.Fatal("重新确认", err)
	}
}

func TestSyncOutletsDeletion(t *testing.T) {
	for _, ref := range []string{"device", "rule-update-target", "program-update-target", "doh", "feed", "read-error", "free"} {
		t.Run(ref, func(t *testing.T) {
			m := isolated(t)
			rows := outletFixture()
			empty := SyncOutlets{[]SyncSubscription{}, []SyncGroup{}}
			if err := m.ApplyOutlets(t.Context(), openwrt.Revision(empty), rows); err != nil {
				t.Fatal(err)
			}
			switch ref {
			case "device":
				submit(t, m, Command{Action: ref, MAC: "02:11:22:33:44:55", Mode: "smart", Target: rows.Subscriptions[0].ID})
			case "rule-update-target", "program-update-target":
				submit(t, m, Command{Action: ref, Target: rows.Groups[1].ID, Revision: openwrt.Revision("")})
			case "doh":
				m.dohReference = func(id string) (bool, error) { return id == rows.Groups[0].ID, nil }
			case "feed":
				m.BindDNSRules(func(id string) (bool, error) { return id == rows.Subscriptions[1].ID, nil })
			case "read-error":
				m.BindDNSRules(func(string) (bool, error) { return false, ErrStorage })
			}
			err := m.ApplyOutlets(t.Context(), openwrt.Revision(rows), empty)
			after := readOutlets(t, m)
			if ref == "free" {
				if err != nil || !reflect.DeepEqual(after, empty) {
					t.Fatal("应允许同时移除分组及关联订阅", err)
				}
				return
			}
			if err == nil || ref != "read-error" && !errors.Is(err, ErrReferenced) || !reflect.DeepEqual(after, rows) {
				t.Fatal("引用存在或核对失败时应保留原配置", err)
			}
		})
	}
}

func TestSyncOutletsOrderAndRollback(t *testing.T) {
	m := installedKernel(t, firstKernel)
	rows := outletFixture()
	if err := m.ApplyOutlets(t.Context(), openwrt.Revision(readOutlets(t, m)), rows); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	m.apply = func(context.Context, Config, bool) error {
		attempts++
		if attempts == 1 {
			return errStartup
		}
		return nil
	}
	rev := openwrt.Revision(rows)
	slices.Reverse(rows.Subscriptions)
	slices.Reverse(rows.Groups)
	if err := m.ApplyOutlets(t.Context(), rev, rows); err != nil || attempts != 0 || !reflect.DeepEqual(readOutlets(t, m), rows) {
		t.Fatal("仅修改标签顺序时应保持内核运行", err, attempts)
	}
	if err := m.ApplyOutlets(t.Context(), rev, rows); !errors.Is(err, ErrChanged) {
		t.Fatal("标签顺序变更后应复查版本", err)
	}
	rev = openwrt.Revision(rows)
	slices.Reverse(rows.Groups[1].Members)
	rows.Subscriptions[0].URL = "https://example.org/new"
	if err := m.ApplyOutlets(t.Context(), rev, rows); !errors.Is(err, errStartup) || m.Pending() || attempts != 2 || openwrt.Revision(readOutlets(t, m)) != rev {
		t.Fatal("内核启动失败后应一起恢复订阅和分组", err, attempts)
	}
}

func TestSyncOutletsPending(t *testing.T) {
	m, _ := interruptedEdit(t)
	if _, err := m.ReadOutlets(); !errors.Is(err, ErrBusy) {
		t.Fatal("应等待代理变更恢复", err)
	}
	for range 2 {
		m.apply = func(context.Context, Config, bool) error { return errStartup }
		if err := m.ApplyOutlets(t.Context(), "stale", outletFixture()); !errors.Is(err, errStartup) || !m.Pending() {
			t.Fatal("恢复中断时应保留日志", err)
		}
	}
	m.apply = func(context.Context, Config, bool) error { return nil }
	if err := m.ApplyOutlets(t.Context(), "stale", outletFixture()); !errors.Is(err, ErrChanged) || m.Pending() {
		t.Fatal("先恢复再核对版本", err)
	}
}
