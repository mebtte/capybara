package proxy

import (
	"cmp"
	"context"
	"net/url"
)

// ProgramUpdateProxy 在检查版本或下载前重新核对已保存的出口. 代理地址和凭据仅取自本机配置.
func (m *Manager) ProgramUpdateProxy(ctx context.Context, expected string) (*url.URL, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 首次配置代理前保持目录原状, 默认直连.
	present, err := m.hasRoot()
	if err != nil {
		return nil, err
	}
	if !present {
		if expected != "" {
			return nil, ErrChanged
		}
		return nil, nil
	}
	release, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer release()
	// 恢复记录中的新旧出口可能不同, 等待事务结束后再使用已确认的出口.
	if m.Pending() {
		return nil, ErrBusy
	}
	c, _, err := m.load()
	if err != nil {
		return nil, err
	}
	if c.ProgramUpdateTarget != expected {
		return nil, ErrChanged
	}
	if expected == "" {
		return nil, nil
	}
	if !c.Enabled {
		return nil, ErrOffline
	}
	if _, err := m.snapshot(c, nil); err != nil {
		return nil, err
	}
	if err := m.check(c, true); err != nil {
		return nil, err
	}
	if !m.ready(ctx, c) {
		return nil, cmp.Or(ctx.Err(), ErrOffline)
	}
	return programProxyURL(c), nil
}
