// Package runtime 供独立 DNS 服务和设备代理使用. 规则只在独立服务中加载一次.
package runtime

import (
	"net/netip"
	"strings"
	"time"

	"capybara/internal/dnsrules"
	"golang.org/x/net/dns/dnsmessage"
)

type snapshot struct {
	local    map[string]bool
	matcher  *dnsrules.Matcher
	prefixes []netip.Prefix
}

// 沿用代理的本地名称约定. hosts 按全名匹配, 分域转发同时包含子域.
func (s *snapshot) isLocal(name string) bool {
	if !strings.Contains(name, ".") || s.local[name] {
		return true
	}
	for part := name; part != ""; {
		if s.local["+."+part] {
			return true
		}
		_, part, _ = strings.Cut(part, ".")
	}
	return false
}

// 精确 IP 映射由 UCI 驱动 dnsmasq 应答. 此处只识别对应手工命中, 保持原解析路径.
func (s *Service) match(name string, peer netip.Addr, local, explain bool) (dnsrules.Rule, string) {
	view := s.current.Load()
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	local = local || view.isLocal(name)
	rule, source := view.matcher.Match(name)
	if local && (source.ID != dnsrules.ManualSource || rule.Action != "map" || rule.Match != "exact") {
		rule, source = dnsrules.Rule{Action: "default"}, dnsrules.Source{}
	}
	if !explain {
		s.stats.record(time.Now(), peer, name, rule, source.ID)
		if local {
			return dnsrules.Rule{Action: "default"}, ""
		}
	}
	return rule, source.Name
}

func (s *Service) Resolve(peer netip.Addr, h dnsmessage.Header, q dnsmessage.Question) []byte {
	rule, _ := s.match(q.Name.String(), peer, false, false)
	return Answer(h, q, rule)
}

// 自定义应答仅沿用查询 ID 和递归偏好. 缺少对应地址族时返回 NODATA,
// 以免另一地址族和 HTTPS/SVCB 的地址提示绕过映射.
func Answer(h dnsmessage.Header, q dnsmessage.Question, r dnsrules.Rule) []byte {
	if h.Response || h.OpCode != 0 || q.Class != dnsmessage.ClassINET {
		return nil
	}
	reply := dnsmessage.Message{Header: dnsmessage.Header{
		ID: h.ID, Response: true, RecursionDesired: h.RecursionDesired, RecursionAvailable: true, CheckingDisabled: h.CheckingDisabled,
	}, Questions: []dnsmessage.Question{q}}
	switch r.Action {
	case "block":
		reply.RCode = dnsmessage.RCodeNameError
	case "map":
		rr := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, TTL: 30}}
		if q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeALL {
			if addr, err := netip.ParseAddr(r.IPv4); err == nil && addr.Is4() {
				rr.Body = &dnsmessage.AResource{A: addr.As4()}
				reply.Answers = append(reply.Answers, rr)
			}
		}
		if q.Type == dnsmessage.TypeAAAA || q.Type == dnsmessage.TypeALL {
			if addr, err := netip.ParseAddr(r.IPv6); err == nil && addr.Is6() {
				rr.Body = &dnsmessage.AAAAResource{AAAA: addr.As16()}
				reply.Answers = append(reply.Answers, rr)
			}
		}
	default:
		return nil
	}
	packet, _ := reply.Pack()
	return packet
}
