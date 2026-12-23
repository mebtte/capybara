package dnsconfig

import (
	"context"
	"slices"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

// 旧 API 只提交受管 UCI 地址. 沿用原来的地址顺序和版本, 同步刷新运行清单,
// 防止已删除的精确映射在独立 DNS 服务中变成旧的例外.
func (m *Manager) SetHosts(ctx context.Context, revision string, target []openwrt.Host) error {
	unlock, err := m.configLock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.recoverLocked(ctx); err != nil {
		return err
	}
	c, hosts, err := m.current(ctx)
	if err != nil {
		return err
	}
	if slices.Equal(hosts, target) {
		return m.device.SetHosts(ctx, revision, target)
	}
	if openwrt.HostsRevision(hosts) != revision {
		return openwrt.ErrHostsChanged
	}
	next := c.clone()
	rules, err := dnsrules.NormalizeRules(WithHosts(c.Rules, target))
	if err != nil {
		return openwrt.ErrHostConflict
	}
	next.Rules = rules
	return m.commit(ctx, c, next, hosts, target)
}
