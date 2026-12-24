package proxy

import (
	"context"
	"slices"

	"capybara/internal/openwrt"
)

// 比较定义时忽略标签顺序, 保留分组成员的故障转移顺序.
func (c Config) sameOutlets(rows SyncOutlets) bool {
	if len(rows.Subscriptions) != len(c.Subscriptions) || len(rows.Groups) != len(c.Groups) {
		return false
	}
	for _, s := range rows.Subscriptions {
		if i := c.subscription(s.ID); i < 0 || c.Subscriptions[i].syncSubscription() != s {
			return false
		}
	}
	for _, g := range rows.Groups {
		i := c.group(g.ID)
		if i < 0 || c.Groups[i].Name != g.Name || c.Groups[i].Strategy != g.Strategy || !slices.Equal(c.Groups[i].Members, g.Members) {
			return false
		}
	}
	return true
}

// 分组引用已由目标快照校验. 设备, 更新出口和 DNS 引用只在本机维护, 删除前持锁复查.
func (m *Manager) checkRemovedOutlets(c, next Config) error {
	for _, id := range slices.Concat(outletIDs(c.Subscriptions, c.SubscriptionOrder), outletIDs(c.Groups, c.GroupOrder)) {
		if next.hasOutlet(id) {
			continue
		}
		if c.usesOutlet(id) {
			return ErrReferenced
		}
		if err := m.checkDNSReferences(id); err != nil {
			if err == errDoHReferenced || err == errFeedReferenced {
				return ErrReferenced
			}
			return err
		}
	}
	return nil
}

// ApplyOutlets 在代理事务中一次提交订阅和分组. 版本只覆盖两个有序列表, 其它设置沿用最新值.
func (m *Manager) ApplyOutlets(ctx context.Context, revision string, rows SyncOutlets) error {
	next, err := rows.config()
	if err != nil {
		return err
	}
	release, err := m.lock()
	if err != nil {
		return err
	}
	defer release()
	if err := m.recoverLocked(ctx); err != nil {
		return err
	}
	c, data, err := m.load()
	if err != nil {
		return err
	}
	if openwrt.Revision(c.syncOutlets()) != revision {
		return ErrChanged
	}
	if err := m.checkRemovedOutlets(c, next); err != nil {
		return err
	}
	before, err := m.snapshot(c, data)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if data != nil && c.sameOutlets(rows) {
		// 仅重排标签时沿用原始模板和运行中的内核.
		c.SubscriptionOrder = outletIDs(next.Subscriptions, nil)
		c.GroupOrder = outletIDs(next.Groups, nil)
		return m.saveSettings(before, c)
	}
	if c.Secret == "" {
		c.Secret = randomHex(32)
	}
	if c.Version != "" {
		if err := m.preflight(ctx, c); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 内容变化时直接按同步顺序建立两个列表. 后续拖动再单独写入标签顺序.
	c.Subscriptions, c.Groups = next.Subscriptions, next.Groups
	c.SubscriptionOrder, c.GroupOrder = nil, nil
	return m.commit(ctx, before, c, nil, func(Progress) {})
}
