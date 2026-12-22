package proxy

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"capybara/internal/openwrt"
)

func addOutletPair(t *testing.T, m *Manager, name string) {
	t.Helper()
	submit(t, m, Command{Action: "group", Name: name, Strategy: "fallback", Members: []Member{}})
	submit(t, m, Command{Action: "subscription", Name: "订阅 " + name, URL: "https://example.com/sub?token=" + name})
}

func rejectStaleOrders(t *testing.T, m *Manager, orders ...Command) {
	t.Helper()
	for _, order := range orders {
		if !errors.Is(m.Check(order), ErrChanged) || !errors.Is(m.Execute(t.Context(), order, nil, nil), ErrChanged) {
			t.Fatal("接受过期排序", order.Action)
		}
	}
}

func TestOutletOrderAndConflict(t *testing.T) {
	m := installedKernel(t, firstKernel)
	addOutletPair(t, m, "香港")
	addOutletPair(t, m, "东京")
	before := snapshotState(t, m)
	a, b := before.Groups[0], before.Groups[1]
	x, y := before.Subscriptions[0], before.Subscriptions[1]
	groups := Command{Action: "group-order", Revision: before.GroupOrderRevision, IDs: []string{b.ID, a.ID}}
	subs := Command{Action: "subscription-order", Revision: before.SubscriptionOrderRevision, IDs: []string{y.ID, x.ID}}
	// 两端从同一快照开始拖动, 期间修改名称. 两类顺序和每个出口的版本独立核对.
	submit(t, m, Command{Action: "group", ID: a.ID, Revision: a.Revision, Name: "香港 2", Strategy: a.Strategy, Members: a.Members})
	submit(t, m, Command{Action: "subscription", ID: x.ID, Revision: x.Revision, Name: "订阅 2"})
	edited := snapshotState(t, m)
	template, err := readFile(m.path(templateFile))
	if err != nil {
		t.Fatal(err)
	}
	m.apply = func(context.Context, Config, bool) error {
		t.Fatal("标签排序触发了 Mihomo 重载")
		return nil
	}
	submit(t, m, groups)
	submit(t, m, subs)
	now := snapshotState(t, m)
	if now.GroupOrderRevision == before.GroupOrderRevision || !reflect.DeepEqual(now.Groups, []Group{b, edited.Groups[0]}) {
		t.Fatal(now.Groups)
	}
	if now.SubscriptionOrderRevision == before.SubscriptionOrderRevision ||
		!reflect.DeepEqual(now.Subscriptions, []Subscription{y, edited.Subscriptions[0]}) ||
		now.Subscriptions[0].URL != "" || now.Subscriptions[1].URL != "" {
		t.Fatal("订阅排序后的版本, 名称或地址脱敏异常")
	}
	c, _, err := m.load()
	if err != nil || !slices.Equal(c.GroupOrder, groups.IDs) || c.Groups[0].ID != a.ID ||
		!slices.Equal(c.SubscriptionOrder, subs.IDs) || c.Subscriptions[0].ID != x.ID {
		t.Fatal(c.GroupOrder, c.SubscriptionOrder, err)
	}
	if got, err := buildConfig(c); err != nil || !bytes.Equal(got, template) || c.Template != digestOf(template) {
		t.Fatal("排序改变了代理模板", err)
	}
	// 旧页面须核对当前顺序后再调回原位.
	groups.IDs, subs.IDs = []string{a.ID, b.ID}, []string{x.ID, y.ID}
	rejectStaleOrders(t, m, groups, subs)
	groups.Revision, subs.Revision = now.GroupOrderRevision, now.SubscriptionOrderRevision
	submit(t, m, subs)
	submit(t, m, groups)
	got := snapshotState(t, m)
	if got.GroupOrderRevision != before.GroupOrderRevision || got.Groups[0].ID != a.ID ||
		got.SubscriptionOrderRevision != before.SubscriptionOrderRevision || got.Subscriptions[0].ID != x.ID {
		t.Fatal("重新确认后的顺序异常")
	}
}

func TestOutletOrderAddDeleteAndValidation(t *testing.T) {
	m := isolated(t)
	if s := snapshotState(t, m); s.Groups == nil || !openwrt.ValidRevision(s.GroupOrderRevision) ||
		s.Subscriptions == nil || !openwrt.ValidRevision(s.SubscriptionOrderRevision) {
		t.Fatal(s)
	}
	addOutletPair(t, m, "香港")
	addOutletPair(t, m, "东京")
	s := snapshotState(t, m)
	a, b := s.Groups[0], s.Groups[1]
	x, y := s.Subscriptions[0], s.Subscriptions[1]
	groups := Command{Action: "group-order", Revision: s.GroupOrderRevision, IDs: []string{b.ID, a.ID}}
	subs := Command{Action: "subscription-order", Revision: s.SubscriptionOrderRevision, IDs: []string{y.ID, x.ID}}
	for _, order := range []Command{groups, subs} {
		first, second := order.IDs[0], order.IDs[1]
		for _, ids := range [][]string{nil, {}, {first}, {first, first}, {"all", second}, {first, second, "other"}} {
			bad := order
			bad.IDs = ids
			if err := m.Execute(t.Context(), bad, nil, nil); !errors.Is(err, ErrInvalid) {
				t.Fatal(order.Action, ids, err)
			}
		}
		submit(t, m, order)
	}
	s = snapshotState(t, m)
	groups.Revision, subs.Revision = s.GroupOrderRevision, s.SubscriptionOrderRevision
	addOutletPair(t, m, "新加坡")
	rejectStaleOrders(t, m, groups, subs)
	s = snapshotState(t, m)
	if s.Groups[0].ID != b.ID || s.Groups[1].ID != a.ID || s.Groups[2].Name != "新加坡" ||
		s.Subscriptions[0].ID != y.ID || s.Subscriptions[1].ID != x.ID || s.Subscriptions[2].Name != "订阅 新加坡" {
		t.Fatal("新增出口未追加到末尾")
	}
	groups.Revision, subs.Revision = s.GroupOrderRevision, s.SubscriptionOrderRevision
	groups.IDs, subs.IDs = append(groups.IDs, s.Groups[2].ID), append(subs.IDs, s.Subscriptions[2].ID)
	submit(t, m, Command{Action: "delete", ID: a.ID, Revision: a.Revision})
	submit(t, m, Command{Action: "delete", ID: x.ID, Revision: x.Revision})
	rejectStaleOrders(t, m, groups, subs)
	after := snapshotState(t, m)
	if len(after.Groups) != 2 || after.Groups[0].ID != b.ID || after.Groups[1].ID != s.Groups[2].ID ||
		len(after.Subscriptions) != 2 || after.Subscriptions[0].ID != y.ID || after.Subscriptions[1].ID != s.Subscriptions[2].ID {
		t.Fatal("删除出口后其余标签顺序异常")
	}
}
