package dnsconfig

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"slices"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

func (m *Manager) State(ctx context.Context) (State, error) {
	unlock, err := m.configLock(ctx)
	if err != nil {
		return State{}, err
	}
	defer unlock()
	c, _, err := m.current(ctx)
	if err != nil {
		return State{}, err
	}
	s := c.state()
	_, statErr := os.Lstat(m.path(configFile))
	s.Absent = os.IsNotExist(statErr)
	if m.Pending() {
		s.Error = "域名规则有待恢复的变更, 请查看设置中的系统恢复"
	}
	s.Running = m.downloading()
	return s, nil
}

func (m *Manager) change(ctx context.Context, edit func(*config) error) error {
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
	next := c.clone()
	if err := edit(&next); err != nil {
		return err
	}
	if openwrt.Revision(c) == openwrt.Revision(next) {
		return nil
	}
	// 新建引用与删除代理出口互斥. 已失效的旧出口仍允许用户改回直连.
	var ids []string
	for _, s := range next.Subscriptions {
		if s.Target != "" && !uses(c, s.Target) {
			ids = append(ids, s.Target)
		}
	}
	if len(ids) > 0 {
		release, err := dnsrules.LockFeedTargets(ctx, m.proxy, ids)
		if err != nil {
			return err
		}
		defer release()
	}
	target := hosts
	if !slices.Equal(hostsOf(c.Rules), hostsOf(next.Rules)) {
		target = hostsOf(next.Rules)
	}
	return m.commit(ctx, c, next, hosts, target)
}
func (m *Manager) SetRules(ctx context.Context, revision string, rows []dnsrules.Rule) error {
	target, err := dnsrules.NormalizeRules(rows)
	if err != nil {
		return err
	}
	return m.change(ctx, func(c *config) error {
		if openwrt.Revision(c.Rules) != revision {
			return ErrChanged
		}
		c.Rules = target
		return nil
	})
}

func ValidateSubscriptions(rows []dnsrules.Subscription) error {
	ids := map[string]bool{}
	n := 0
	for _, s := range rows {
		if err := dnsrules.ValidateSubscription(s); err != nil {
			return err
		}
		if !s.Preset {
			n++
			if !openwrt.ValidRevision(s.ID) || n > 32 {
				return ErrSubscription
			}
		}
		if ids[s.ID] {
			return ErrSubscription
		}
		ids[s.ID] = true
	}
	return nil
}

// WebDAV 只交换用户添加的定义. 代理出口, 已下载内容和预置项始终从本机读取.
func Custom(rows []dnsrules.Subscription) []dnsrules.Subscription {
	out := []dnsrules.Subscription{}
	for _, s := range rows {
		if !s.Preset {
			s.Target = ""
			out = append(out, s)
		}
	}
	return out
}
func (m *Manager) SyncSubscriptions(ctx context.Context, revision string, rows []dnsrules.Subscription) error {
	if rows == nil || !slices.Equal(rows, Custom(rows)) || ValidateSubscriptions(rows) != nil {
		return ErrSubscription
	}
	return m.change(ctx, func(c *config) error {
		if openwrt.Revision(Custom(c.Subscriptions)) != revision {
			return ErrChanged
		}
		_, presets := c.groups()
		kept := make([]dnsrules.Subscription, 0, len(rows)+len(presets))
		for _, s := range rows {
			if i := c.index(s.ID); i >= 0 {
				s.Target = c.Subscriptions[i].Target
			}
			kept = append(kept, s)
		}
		return c.replace(append(kept, presets...))
	})
}
func (c *config) replace(list []dnsrules.Subscription) error {
	if err := ValidateSubscriptions(list); err != nil {
		return err
	}
	caches := map[string]Cache{}
	for _, s := range list {
		cache := c.Caches[s.ID]
		i := c.index(s.ID)
		if i < 0 || c.Subscriptions[i].URL != s.URL || c.Subscriptions[i].Action != s.Action || c.Subscriptions[i].Format != s.Format {
			cache = Cache{Pending: s.Enabled}
		} else if s.Enabled && (!c.Subscriptions[i].Enabled || c.Subscriptions[i].Target != s.Target) {
			cache.Pending = true
		}
		if !s.Enabled {
			cache.Pending = false
		}
		caches[s.ID] = cache
	}
	c.Subscriptions, c.Caches = list, caches
	return nil
}
func (m *Manager) Edit(ctx context.Context, revision string, s dnsrules.Subscription, remove bool) error {
	return m.change(ctx, func(c *config) error {
		if openwrt.Revision(c.Subscriptions) != revision {
			return ErrChanged
		}
		list := slices.Clone(c.Subscriptions)
		i := c.index(s.ID)
		switch {
		case remove:
			if i < 0 || list[i].Preset {
				return ErrSubscription
			}
			list = slices.Delete(list, i, i+1)
		case s.ID == "" && !s.Preset:
			var id [16]byte
			rand.Read(id[:])
			s.ID = hex.EncodeToString(id[:])
			custom, _ := c.groups()
			list = slices.Insert(list, len(custom), s)
		case i < 0 || s.Preset != list[i].Preset:
			return ErrSubscription
		default:
			list[i] = s
		}
		return c.replace(list)
	})
}

func (m *Manager) Explain(ctx context.Context, name string) (dnsrules.Rule, string, error) {
	q, err := dnsrules.NormalizeName(name)
	if err != nil {
		return dnsrules.Rule{}, "", err
	}
	unlock, err := m.configLock(ctx)
	if err != nil {
		return dnsrules.Rule{}, "", err
	}
	defer unlock()
	c, _, err := m.current(ctx)
	if err != nil {
		return dnsrules.Rule{}, "", err
	}
	for _, r := range c.Rules {
		if managed(r) && r.Name == q {
			return r, "自定义规则", nil
		}
	}
	if m.lookup != nil {
		body, err := c.manifest()
		if err != nil {
			return dnsrules.Rule{}, "", err
		}
		if len(body) == 0 {
			return dnsrules.Rule{Action: "default"}, "", nil
		}
		return m.lookup(ctx, q)
	}
	x := dnsrules.Manifest{Rules: c.Rules}
	for _, s := range c.Subscriptions {
		if v := c.Caches[s.ID]; s.Enabled && v.Digest != "" {
			x.Sources = append(x.Sources, dnsrules.Source{ID: s.ID, Name: s.Name, Digest: v.Digest, Count: v.Count})
		}
	}
	matcher, err := x.Build(m.root)
	if err != nil {
		return dnsrules.Rule{}, "", ErrStorage
	}
	r, source := matcher.Explain(q)
	return r, source, nil
}
