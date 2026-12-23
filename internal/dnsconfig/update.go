package dnsconfig

import (
	"context"
	"errors"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

// 下载持有独立进程锁, 等待网络时仍可以编辑和停用. 提交前核对订阅, 过期内容直接丢弃.
func (m *Manager) Start(ctx context.Context, revision, id string, scheduled bool) (func(context.Context) error, error) {
	release, err := m.lock("download")
	if err != nil {
		return nil, err
	}
	unlock, err := m.configLock(ctx)
	if err != nil {
		release()
		return nil, err
	}
	if err = m.recoverLocked(ctx); err != nil {
		unlock()
		release()
		return nil, err
	}
	c, err := m.load()
	unlock()
	if err != nil {
		release()
		return nil, err
	}
	if revision != "" && revision != openwrt.Revision(c.Subscriptions) {
		release()
		return nil, ErrChanged
	}
	var list []dnsrules.Subscription
	for _, s := range c.Subscriptions {
		if !s.Enabled || id != "" && s.ID != id {
			continue
		}
		cache := c.Caches[s.ID]
		// 在整点轮次比较上次成功所在的小时, 避免每次下载耗时使更新时间逐日推迟.
		if revision != "" || cache.Pending || scheduled && s.UpdateHours > 0 && time.Now().Unix()/3600-cache.UpdatedAt/3600 >= int64(s.UpdateHours) {
			list = append(list, s)
		}
	}
	if len(list) == 0 {
		release()
		if revision != "" && id != "" {
			return nil, ErrChanged
		}
		return nil, nil
	}
	return func(ctx context.Context) error {
		defer release()
		var failure error
		for _, s := range list {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := m.refresh(ctx, s); err != nil {
				failure = err
			}
		}
		return failure
	}, nil
}

func (m *Manager) refresh(ctx context.Context, s dnsrules.Subscription) error {
	// 前一个下载可能耗时较长. 联系下一来源前再次检查地址, 出口和启用状态.
	unlock, err := m.configLock(ctx)
	if err != nil {
		return err
	}
	if err := m.recoverLocked(ctx); err != nil {
		unlock()
		return err
	}
	current, err := m.load()
	unlock()
	if err != nil {
		return err
	}
	if i := current.index(s.ID); i < 0 || current.Subscriptions[i] != s {
		return ErrChanged
	}
	rows, ignored, problem := m.fetch(ctx, m.proxy, s)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var digest string
	var body []byte
	if problem == nil {
		body, digest, problem = dnsrules.EncodeFeed(rows)
	}
	if problem == nil && len(rows) == 0 {
		problem = errors.New("订阅中没有有效规则")
	}
	updated := Cache{Digest: digest, UpdatedAt: time.Now().Unix(), Count: len(rows), Ignored: ignored}
	rows = nil
	edit := func(c *config) error {
		if i := c.index(s.ID); i < 0 || c.Subscriptions[i] != s {
			return ErrChanged
		}
		if problem != nil {
			cache := c.Caches[s.ID]
			cache.Error = problem.Error()
			cache.Pending = false
			c.Caches[s.ID] = cache
			return nil
		}
		c.Caches[s.ID] = updated
		if _, err := c.manifest(); err != nil {
			return err
		}
		return m.storeCache(digest, body)
	}
	err = m.change(ctx, edit)
	if problem == nil && err != nil && !errors.Is(err, ErrChanged) {
		problem = ErrApply
		if errors.Is(err, ErrStorage) {
			problem = ErrStorage
		}
		if errors.Is(err, ErrTooMany) {
			problem = ErrTooMany
		}
		return m.change(ctx, edit)
	}
	return err
}

func (m *Manager) Auto(ctx context.Context, pendingOnly bool) error {
	work, err := m.Start(ctx, "", "", !pendingOnly)
	if err != nil || work == nil {
		return err
	}
	return work(ctx)
}
