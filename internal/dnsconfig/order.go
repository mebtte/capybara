package dnsconfig

import (
	"context"
	"errors"
	"slices"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

var ErrOrder = errors.New("请提交同一组内所有订阅的 ID, 每个 ID 仅出现一次")

// 保存和加载都采用实际匹配顺序. 旧配置中的自定义项整体移到前面,
// 预置项按本机记录的顺序恢复, 新版本增加的预置项排在本组末尾.
func (c *config) restoreSubscriptions() error {
	defaults := dnsrules.Presets()
	custom := make([]dnsrules.Subscription, 0, len(c.Subscriptions))
	presets := make([]dnsrules.Subscription, 0, len(defaults))
	seen := make(map[string]bool, len(defaults))
	for _, s := range c.Subscriptions {
		if !s.Preset {
			custom = append(custom, s)
			continue
		}
		if seen[s.ID] {
			return ErrStorage
		}
		seen[s.ID] = true
		for _, p := range defaults {
			if s.ID != p.ID {
				continue
			}
			if p.URL != s.URL || p.Format != s.Format || p.Action != s.Action {
				c.Caches[p.ID] = Cache{Pending: s.Enabled}
			}
			p.Enabled, p.Target, p.UpdateHours = s.Enabled, s.Target, s.UpdateHours
			presets = append(presets, p)
			break
		}
	}
	for _, p := range defaults {
		if !seen[p.ID] {
			presets = append(presets, p)
		}
	}
	c.Subscriptions = append(custom, presets...)
	if ValidateSubscriptions(c.Subscriptions) != nil {
		return ErrStorage
	}
	return nil
}

func (c config) groups() (custom, presets []dnsrules.Subscription) {
	i := slices.IndexFunc(c.Subscriptions, func(s dnsrules.Subscription) bool { return s.Preset })
	if i < 0 {
		i = len(c.Subscriptions)
	}
	return c.Subscriptions[:i:i], c.Subscriptions[i:]
}

// 排序只校验本组的 ID 序列. 更新统计, 编辑订阅和对另一组排序可独立提交.
func orderRevision(group []dnsrules.Subscription) string {
	ids := make([]string, len(group))
	for i, row := range group {
		ids[i] = row.ID
	}
	return openwrt.Revision(ids)
}

func (m *Manager) Reorder(ctx context.Context, revision string, preset bool, ids []string) error {
	return m.change(ctx, func(c *config) error {
		group, presets := c.groups()
		if preset {
			group = presets
		}
		if orderRevision(group) != revision {
			return ErrChanged
		}
		if len(ids) == 0 || len(ids) != len(group) {
			return ErrOrder
		}
		// 仅移动锁内重读的现有记录, 保留出口, 启用状态和已下载的名单.
		byID := make(map[string]dnsrules.Subscription, len(group))
		for _, row := range group {
			byID[row.ID] = row
		}
		for i, id := range ids {
			row, ok := byID[id]
			if !ok {
				return ErrOrder
			}
			group[i] = row
			delete(byID, id)
		}
		return nil
	})
}
