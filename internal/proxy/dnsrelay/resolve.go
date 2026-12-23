// Package dnsrelay 为独立的 capybara-proxy 服务选择设备对应的 DNS 出口.
package dnsrelay

import (
	"context"
	"encoding/binary"
	"net/netip"
	"strings"

	filter "capybara/internal/dnsrules/runtime"
	"golang.org/x/net/dns/dnsmessage"
)

type settings struct {
	Clients map[string]string `json:"clients"`
	Egress  map[string]string `json:"egress"`
	Local   []string          `json:"local"`
	Direct  []string          `json:"direct"`
	Proxy   []string          `json:"proxy"`
	Secret  string            `json:"secret"`
}

type exchange func(context.Context, []byte) []byte

type resolver struct {
	ruleSocket           string
	clients              map[netip.Addr]string
	local, direct, proxy map[string]bool
	system               exchange
	exits                map[string]exchange
	empty                func(context.Context, string) bool
}

// 保留 hosts 精确匹配. 分域转发和自定义分流项同时匹配自身与子域.
func domainSet(items []string, local bool) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		if !local {
			if strings.ContainsAny(item, "/:") {
				continue
			}
			if _, err := netip.ParseAddr(item); err == nil {
				continue
			}
			item = "+." + strings.TrimPrefix(item, "*.")
		}
		set[item] = true
	}
	return set
}

func matches(set map[string]bool, name string) bool {
	if set[name] {
		return true
	}
	for {
		if set["+."+name] {
			return true
		}
		_, sub, ok := strings.Cut(name, ".")
		if !ok {
			return false
		}
		name = sub
	}
}

func question(packet []byte) (dnsmessage.Header, dnsmessage.Question, bool) {
	var p dnsmessage.Parser
	h, err := p.Start(packet)
	if err != nil || h.OpCode != 0 || binary.BigEndian.Uint16(packet[4:]) != 1 {
		return h, dnsmessage.Question{}, false
	}
	q, err := p.Question()
	return h, q, err == nil && q.Class == dnsmessage.ClassINET
}

func validReply(resp []byte, h dnsmessage.Header, q dnsmessage.Question) (dnsmessage.Header, bool) {
	ah, aq, good := question(resp)
	return ah, good && ah.Response && ah.ID == h.ID && aq.Type == q.Type && strings.EqualFold(aq.Name.String(), q.Name.String())
}

func failure(h dnsmessage.Header, q dnsmessage.Question) []byte {
	h.Response, h.RecursionAvailable, h.RCode = true, true, dnsmessage.RCodeServerFailure
	msg := dnsmessage.Message{Header: h, Questions: []dnsmessage.Question{q}}
	data, _ := msg.Pack()
	return data
}

// 仅在明确命中本地域、直连域名或空分组时使用 dnsmasq.
// 代理解析异常返回 SERVFAIL, 防止把同一查询重新发往可能受污染的系统上游.
func (r *resolver) resolve(ctx context.Context, src netip.Addr, packet []byte, cn func(string) bool) []byte {
	h, q, ok := question(packet)
	if !ok || h.Response {
		return nil
	}
	mode, target, found := strings.Cut(r.clients[src], "-")
	if !found || (mode != "smart" && mode != "global") || r.exits[target] == nil {
		return failure(h, q)
	}
	name := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
	local := !strings.Contains(name, ".") || matches(r.local, name)
	// 本地域名只计数, 始终沿用 dnsmasq. 其他查询在同一次规则匹配中完成统计.
	if r.ruleSocket != "" {
		if reply := filter.Proxy(ctx, r.ruleSocket, src, h, q, local); reply != nil {
			return reply
		}
	}
	if !local && mode == "smart" {
		local = matches(r.direct, name) || !matches(r.proxy, name) && cn != nil && cn(name)
	}
	// 订阅更新后旧 HTTPS 连接可能还可用. 使用连接池前先确认分组是否已变空.
	send := r.exits[target]
	if local || (strings.HasPrefix(target, "g") && r.empty(ctx, target)) {
		send = r.system
	}
	resp := send(ctx, packet)
	if _, ok := validReply(resp, h, q); ok {
		return resp
	}
	return failure(h, q)
}
