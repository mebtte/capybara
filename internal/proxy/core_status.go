package proxy

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

// 控制器响应中还包含地址和连接元数据. 仅向界面提供节点的名称和检测结果.
type coreHealth struct {
	Alive   bool
	History []struct{ Delay int }
}

type coreProvider struct {
	Proxies []struct {
		Name string
		coreHealth
		Extra map[string]coreHealth
	}
	UpdatedAt        time.Time
	SubscriptionInfo struct{ Upload, Download, Total, Expire int64 }
}

func (p coreProvider) fill(s *Subscription, now time.Time) {
	if p.UpdatedAt.Unix() > 0 {
		s.UpdatedAt = p.UpdatedAt.Unix()
		if hours := s.hours(); hours > 0 {
			s.NextAt = s.UpdatedAt + int64(hours)*3600
			if now.Unix() > s.NextAt+300 {
				s.Error = "订阅已超过更新周期, 正在使用上次保存的节点"
			}
		}
	}
	info := p.SubscriptionInfo
	s.Total = uint64(max(0, info.Total))
	s.Used = uint64(max(0, info.Upload)) + uint64(max(0, info.Download))
	s.ExpiresAt = max(0, info.Expire)
	s.Nodes = make([]Node, 0, len(p.Proxies))
	for _, entry := range p.Proxies {
		name, ok := strings.CutPrefix(entry.Name, s.ID+":")
		if !ok || !validText(name, 256) {
			continue
		}
		health := entry.coreHealth
		// 连通性以配置的检查地址与预期状态码为准.
		if known, ok := entry.Extra[coreHealthURL]; ok {
			health = known
		}
		n := Node{Name: name, Alive: health.Alive}
		if l := len(health.History); l != 0 && n.Alive {
			n.Delay = max(0, health.History[l-1].Delay)
		}
		s.Nodes = append(s.Nodes, n)
	}
	if len(s.Nodes) == 0 {
		s.Error = "尚未获取到节点, 请检查订阅或重新更新"
	}
}

type coreRulesStatus struct {
	Providers map[string]struct {
		UpdatedAt time.Time
		RuleCount int
	}
}

func (status coreRulesStatus) fill(r *Rules, now time.Time) {
	for _, name := range []string{"domain-cn", "ip-cn"} {
		entry := status.Providers[name]
		if entry.RuleCount <= 0 || entry.UpdatedAt.IsZero() {
			r.Error = "内置分流规则未加载, 请更新重试"
			return
		}
		if r.UpdatedAt == 0 || entry.UpdatedAt.Unix() < r.UpdatedAt {
			r.UpdatedAt = entry.UpdatedAt.Unix()
		}
	}
	if now.Unix() > r.UpdatedAt+dailyInterval+300 {
		r.Error = "规则已超过更新周期, 正在使用上次保存的规则"
	}
}

func readCore(ctx context.Context, c Config, s *State) {
	localController(c).read(ctx, c, s)
}

func (api controller) read(ctx context.Context, c Config, s *State) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	s.Service.Running = api.ready(ctx, c.Version)
	if !s.Service.Running {
		return
	}
	var subscriptions struct{ Providers map[string]coreProvider }
	var groups struct {
		Proxies map[string]struct{ Now string }
	}
	var traffic struct{ Up, Down uint64 }
	var rules coreRulesStatus
	// /traffic 推送间隔为一秒. 与节点和规则查询并发, 控制打开页面的总等待时间.
	var wg sync.WaitGroup
	fetch := func(path string, dst any) { wg.Go(func() { api.call(ctx, http.MethodGet, path, dst) }) }
	fetch("/traffic", &traffic)
	fetch("/providers/rules", &rules)
	if len(c.Subscriptions) > 0 {
		fetch("/providers/proxies", &subscriptions)
		fetch("/proxies", &groups)
	}
	wg.Wait()
	now := time.Now()
	s.Service.Upload, s.Service.Download = traffic.Up, traffic.Down
	rules.fill(&s.Rules, now)
	for i := range s.Subscriptions {
		sub := &s.Subscriptions[i]
		subscriptions.Providers["src-"+sub.ID].fill(sub, now)
		if name, ok := strings.CutPrefix(groups.Proxies[sub.ID].Now, sub.ID+":"); ok && validText(name, 256) {
			sub.Current = name
		}
	}
	for i := range s.Groups {
		g := &s.Groups[i]
		if id, name, ok := strings.Cut(groups.Proxies[g.ID].Now, ":"); ok && validText(name, 256) {
			for _, member := range g.Members {
				if member.Subscription == id && (member.All || member.Node == name) {
					g.CurrentSubscription, g.Current = id, name
					break
				}
			}
		}
	}
}
