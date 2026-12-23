package proxy

import (
	"context"
	"net/url"
	"os"

	"capybara/internal/doh"
	"capybara/internal/openwrt"
)

// DoH 配置只保存稳定 ID. 出口校验和删除共用代理目录锁, 直到 DoH 事务结束.
// 以代理目录锁为边界, 删除时只读 DoH 快照, 避免反向获取 DHCP 写锁.
func (m *Manager) BindDoH(device *openwrt.Client) {
	device.SetDoHProxy(m)
	m.dohReference = device.DoHUsesOutlet
}

// BindDNSRules 在启动时登记订阅出口引用. 删除检查已持有代理锁, 回调只读取原子发布的快照.
func (m *Manager) BindDNSRules(reference func(string) (bool, error)) {
	m.feedReference = reference
}

// LockDoHOutlets 只返回仍存在的出口, 便于一次测试逐个报告已被删除的服务商出口.
// 保存未启用的设置时只核对引用, 实际请求前另核对内核和转发器.
func (m *Manager) LockDoHOutlets(ctx context.Context, ids []string, running bool) (map[string]*url.URL, func(), error) {
	if _, err := os.Lstat(m.root); err != nil {
		return nil, nil, doh.ErrProxy
	}
	release, err := m.lock()
	if err != nil {
		return nil, nil, doh.ErrProxy
	}
	fail := func() (map[string]*url.URL, func(), error) {
		release()
		return nil, nil, doh.ErrProxy
	}
	if m.Pending() {
		return fail()
	}
	c, _, err := m.load()
	if err != nil || ctx.Err() != nil {
		return fail()
	}
	if running {
		if !c.Enabled || c.Relay == "" || c.Relay != relayDigest() {
			return fail()
		}
		if _, err := m.snapshot(c, nil); err != nil || m.check(c, true) != nil || !m.ready(ctx, c) {
			return fail()
		}
	}
	outlets := map[string]*url.URL{}
	for _, id := range ids {
		if c.hasOutlet(id) {
			outlets[id] = doh.ProxyURL(c.Secret, id)
		}
	}
	return outlets, release, nil
}
