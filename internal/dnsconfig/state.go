// Package dnsconfig 将自定义规则, 系统映射和独立服务使用的订阅快照一起提交.
package dnsconfig

import (
	"context"
	"errors"
	"net/netip"
	"slices"

	"capybara/internal/dnsrules"
	"capybara/internal/layout"
	"capybara/internal/openwrt"
)

const Root = layout.DNS

var (
	ErrChanged      = errors.New("域名规则已变化, 请核对最新内容")
	ErrBusy         = errors.New("正在处理域名规则, 请稍后重试")
	ErrConflict     = errors.New("请核对已有的域名映射和 DNS 规则文件")
	ErrStorage      = errors.New("请检查域名规则目录和可用存储空间")
	ErrApply        = errors.New("应用域名规则失败, 请检查 DNS 服务, 防火墙和定时任务")
	ErrSubscription = errors.New("请核对订阅名称, 地址和更新周期")
)

type device interface {
	Hosts(context.Context) ([]openwrt.Host, error)
	SetHosts(context.Context, string, []openwrt.Host) error
	SetDNSUpdates(context.Context, bool) error
}

type Manager struct {
	root   string
	device device
	proxy  dnsrules.FeedProxy
	apply  func(context.Context, bool) error
	lookup func(context.Context, string) (dnsrules.Rule, string, error)
	fetch  func(context.Context, dnsrules.FeedProxy, dnsrules.Subscription) ([]dnsrules.Rule, int, error)
}

func New(root string, d device, p dnsrules.FeedProxy, apply func(context.Context, bool) error) *Manager {
	return &Manager{root: root, device: d, proxy: p, apply: apply, fetch: dnsrules.Fetch}
}

// 服务启用后直接向常驻匹配器查询, 避免面板重复加载订阅.
func (m *Manager) BindLookup(lookup func(context.Context, string) (dnsrules.Rule, string, error)) {
	m.lookup = lookup
}

type Cache struct {
	Digest    string `json:"digest,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
	Count     int    `json:"count,omitempty"`
	Ignored   int    `json:"ignored,omitempty"`
	Error     string `json:"error,omitempty"`
	Pending   bool   `json:"pending,omitempty"`
}
type config struct {
	Rules         []dnsrules.Rule
	Subscriptions []dnsrules.Subscription
	Caches        map[string]Cache
}

func (c config) clone() config {
	out := config{slices.Clone(c.Rules), slices.Clone(c.Subscriptions), map[string]Cache{}}
	for k, v := range c.Caches {
		out.Caches[k] = v
	}
	return out
}
func (c config) index(id string) int {
	return slices.IndexFunc(c.Subscriptions, func(s dnsrules.Subscription) bool { return s.ID == id })
}
func (c config) scheduled() bool {
	for _, s := range c.Subscriptions {
		if s.Enabled && (s.UpdateHours > 0 || c.Caches[s.ID].Pending) {
			return true
		}
	}
	return false
}

type FeedStatus struct {
	dnsrules.Subscription
	Cache
	Updating bool `json:"updating,omitempty"`
}
type State struct {
	Absent                bool            `json:"-"`
	Rules                 []dnsrules.Rule `json:"rules"`
	Revision              string          `json:"revision"`
	Subscriptions         []FeedStatus    `json:"subscriptions"`
	SubscriptionsRevision string          `json:"subscriptionsRevision"`
	CustomRevision        string          `json:"customRevision"`
	PresetRevision        string          `json:"presetRevision"`
	Running               bool            `json:"running"`
	Error                 string          `json:"error,omitempty"`
}

func (c config) state() State {
	custom, presets := c.groups()
	s := State{
		Rules: c.Rules, Revision: openwrt.Revision(c.Rules), SubscriptionsRevision: openwrt.Revision(c.Subscriptions),
		CustomRevision: orderRevision(custom), PresetRevision: orderRevision(presets),
	}
	for _, f := range c.Subscriptions {
		v := c.Caches[f.ID]
		v.Digest = ""
		s.Subscriptions = append(s.Subscriptions, FeedStatus{f, v, false})
	}
	return s
}

// 精确映射仍以原有 UCI domain 段为准. 旧版分别存放的 A 和 AAAA 自动合并, 编辑时保留备注.
func WithHosts(rules []dnsrules.Rule, hosts []openwrt.Host) []dnsrules.Rule {
	byName := map[string]dnsrules.Rule{}
	order := []string{}
	for _, h := range hosts {
		r, ok := byName[h.Name]
		if !ok {
			r = dnsrules.Rule{Name: h.Name, Action: "map", Match: "exact", Enabled: true}
			order = append(order, h.Name)
		}
		if ip, _ := netip.ParseAddr(h.IP); ip.Is4() {
			r.IPv4 = h.IP
		} else {
			r.IPv6 = h.IP
		}
		byName[h.Name] = r
	}
	out := []dnsrules.Rule{}
	for _, r := range rules {
		if managed(r) {
			row, ok := byName[r.Name]
			if !ok {
				continue
			}
			row.Remark = r.Remark
			r = row
			delete(byName, r.Name)
		}
		out = append(out, r)
	}
	for _, name := range order {
		if row, ok := byName[name]; ok {
			out = append(out, row)
		}
	}
	return out
}
func managed(r dnsrules.Rule) bool { return r.Action == "map" && r.Match == "exact" && r.Enabled }
func hostsOf(rules []dnsrules.Rule) []openwrt.Host {
	out := []openwrt.Host{}
	for _, r := range rules {
		if !managed(r) {
			continue
		}
		for _, addr := range []string{r.IPv4, r.IPv6} {
			if addr != "" {
				out = append(out, openwrt.Host{Name: r.Name, IP: addr})
			}
		}
	}
	return out
}

func (m *Manager) current(ctx context.Context) (config, []openwrt.Host, error) {
	c, err := m.load()
	if err != nil {
		return c, nil, err
	}
	hosts, err := m.device.Hosts(ctx)
	if err != nil {
		return c, nil, err
	}
	c.Rules = WithHosts(c.Rules, hosts)
	if _, err := dnsrules.NormalizeRules(c.Rules); err != nil {
		return c, nil, ErrConflict
	}
	return c, hosts, nil
}
