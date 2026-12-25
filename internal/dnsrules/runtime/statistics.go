package runtime

import (
	"maps"
	"net/netip"
	"sync"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/dnsstats/model"
)

type ruleKey struct{ match, name string }

type bucket struct {
	model.Minute
	manual  map[ruleKey]uint64
	devices map[netip.Addr]uint64
}

// 计数器归进程持有, 热更新匹配器时保留. 仅保存当前和前 5 个分钟桶.
type statistics struct {
	mu      sync.Mutex
	started int64
	minutes [6]bucket
}

func (s *statistics) current(now time.Time) *bucket {
	if s.started == 0 {
		s.started = now.UnixNano()
	}
	minute := now.Unix() / 60
	b := &s.minutes[minute%int64(len(s.minutes))]
	if !b.Rules || b.At != minute*60 {
		*b = bucket{Minute: model.Minute{At: minute * 60, Rules: true}}
	}
	return b
}

// 单分钟内允许整批替换规则和订阅. 限制反复变更导致的历史键增长.
func increment[K comparable](counts *map[K]uint64, key K, limit int) {
	if *counts == nil {
		*counts = make(map[K]uint64)
	}
	if len(*counts) < limit || (*counts)[key] != 0 {
		(*counts)[key]++
	}
}

func (b *bucket) rank(name string, peer netip.Addr) {
	// 分钟内保留已收录的条目, 使每次读取的累计值可直接比较.
	if b.Domains[name] != 0 {
		b.Domains[name]++
	} else if len(b.Domains) < model.MinuteDomainLimit {
		// 经过后缀规则匹配的查询名仍需校验, 限制归档大小和显示内容.
		if domain, err := dnsrules.NormalizeName(name); err == nil {
			increment(&b.Domains, domain, model.MinuteDomainLimit)
		}
	}
	if peer.IsValid() {
		increment(&b.devices, peer.Unmap().WithZone(""), model.MinuteDeviceLimit)
	}
}

// 直连与代理在规则服务完成一次匹配后共用同一入口. 旧版代理只提供域名.
func (s *statistics) record(now time.Time, peer netip.Addr, name string, rule dnsrules.Rule, id string) {
	if peer.IsLoopback() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.current(now)
	b.Queries++
	switch rule.Action {
	case "block":
		b.Blocked++
		if id != "" {
			increment(&b.Sources, id, 129)
		}
		b.rank(name, peer)
	case "map":
		b.Mapped++
	case "allow":
		b.Allowed++
	default:
		return
	}
	switch id {
	case dnsrules.ManualSource:
		increment(&b.manual, ruleKey{rule.Match, rule.Name}, 512)
	case "":
		// 旧清单仅含显示名, 保留总数.
	default:
		increment(&b.SubscriptionHits, id, 128)
	}
}

func (s *statistics) snapshot(now time.Time) model.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.current(now)
	out := model.Snapshot{StartedAt: s.started}
	for i := len(s.minutes) - 1; i >= 0; i-- {
		at := current.At - int64(i)*60
		if at < 0 {
			continue
		}
		b := &s.minutes[(at/60)%int64(len(s.minutes))]
		if b.At != at || !b.Rules {
			continue
		}
		m := b.Minute
		m.Sources = maps.Clone(b.Sources)
		m.SubscriptionHits = maps.Clone(b.SubscriptionHits)
		m.Domains = maps.Clone(b.Domains)
		if len(b.devices) > 0 {
			m.Devices = make(map[string]uint64, len(b.devices))
			for addr, count := range b.devices {
				m.Devices[addr.String()] = count
			}
		}
		for k, count := range b.manual {
			if m.Hits == nil {
				m.Hits = make(map[string]uint64, len(b.manual))
			}
			m.Hits[k.match+":"+k.name] = count
		}
		out.Minutes = append(out.Minutes, m)
	}
	return out
}
