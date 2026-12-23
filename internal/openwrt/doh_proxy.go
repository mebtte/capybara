package openwrt

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"

	"capybara/internal/doh"
)

// 代理管理器持锁读取出口, 对外 API 仅接受订阅和分组 ID.
type DoHProxy interface {
	LockDoHOutlets(context.Context, []string, bool) (map[string]*url.URL, func(), error)
}

func (c *Client) SetDoHProxy(proxy DoHProxy) { c.dohProxy = proxy }

func dohTargets(providers []doh.Provider) []string {
	var ids []string
	for _, p := range providers {
		if p.Target != "" && !slices.Contains(ids, p.Target) {
			ids = append(ids, p.Target)
		}
	}
	return ids
}

// 检查运行配置和中断后可能恢复的配置. 停用后保留的偏好在下次启用时重新核对.
func (c *Client) DoHUsesOutlet(id string) (bool, error) {
	body, err := c.dohRead(dohJournal)
	if err != nil {
		return false, err
	}
	if body != "" {
		var tx dohTransaction
		if json.Unmarshal([]byte(body), &tx) != nil || !tx.valid() {
			return false, doh.ErrConflict
		}
		// 配置文件发布与原子更新事务记录之间可能掉电. 两份配置的出口都要保留到提交.
		if !tx.Committed {
			for _, image := range []dohImage{tx.Before, tx.After} {
				cfg, _ := image.settings()
				if cfg.Enabled && slices.Contains(dohTargets(cfg.Providers), id) {
					return true, nil
				}
			}
		}
	}
	body, err = c.dohRead(dohFile)
	if err != nil || body == "" {
		return false, err
	}
	cfg, err := parseDoH(body)
	return cfg.Enabled && slices.Contains(dohTargets(cfg.Providers), id), err
}

func (c *Client) TestDoH(ctx context.Context, req doh.TestRequest) ([]doh.Result, error) {
	if !req.Valid() {
		return nil, doh.ErrInvalid
	}
	ids := dohTargets(req.Providers)
	if len(ids) == 0 || c.dohProxy == nil {
		return doh.Test(ctx, req)
	}
	outlets, release, err := c.dohProxy.LockDoHOutlets(ctx, ids, true)
	if err != nil {
		// 未就绪时仍然测试本次请求中的直连服务商.
		return doh.Test(ctx, req)
	}
	defer release()
	return doh.TestWithProxies(ctx, req, outlets)
}

// 只修改故障策略或移除失效出口时, 保留操作入口, 允许在代理离线时恢复直连.
func (c *Client) lockDoHProxy(ctx context.Context, before, next doh.Config) (map[string]*url.URL, func(), error) {
	ids := dohTargets(next.Providers)
	if len(ids) == 0 || before.Enabled && (!next.Enabled || sameDoHResolvers(before, next)) {
		return nil, func() {}, nil
	}
	if c.dohProxy == nil {
		return nil, nil, doh.ErrProxy
	}
	outlets, release, err := c.dohProxy.LockDoHOutlets(ctx, ids, next.Enabled)
	if err != nil {
		// 代理停机时仍可增删直连上游. 保留的原出口已经受删除引用检查保护,
		// 代理行预检报告失败, 实际切换仍须至少有一家上游可用.
		if before.Enabled && unchangedProxyRoutes(before, next) {
			return nil, func() {}, nil
		}
		return nil, nil, err
	}
	for _, id := range ids {
		if outlets[id] == nil {
			release()
			return nil, nil, doh.ErrChanged
		}
	}
	return outlets, release, nil
}

func unchangedProxyRoutes(before, next doh.Config) bool {
	for _, p := range next.Providers {
		if p.Target != "" && !slices.ContainsFunc(before.Providers, func(old doh.Provider) bool {
			return old.Target == p.Target && old.URL == p.URL
		}) {
			return false
		}
	}
	return true
}
