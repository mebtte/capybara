package dnsrelay

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"capybara/internal/dnsrules"
	filter "capybara/internal/dnsrules/runtime"
	"golang.org/x/net/dns/dnsmessage"
)

type samplePolicy struct{ matcher *dnsrules.Matcher }

func (samplePolicy) Allows(peer netip.Addr) bool { return peer.IsLoopback() }
func (s samplePolicy) Resolve(_ netip.Addr, h dnsmessage.Header, q dnsmessage.Question) []byte {
	rule, _ := s.matcher.Lookup(q.Name.String())
	return filter.Answer(h, q, rule)
}

// 同时验证 TCP/UDP 的实际应答. 命中域名规则后完整绕过系统上游, 放行沿用原路径.
func TestDirectRules(t *testing.T) {
	m := dnsrules.Manifest{Rules: []dnsrules.Rule{
		{Name: "ads.example", Match: "suffix", Action: "block", Enabled: true},
		{Name: "login.ads.example", Match: "exact", Action: "allow", Enabled: true},
		{Name: "img.example", Match: "subdomains", Action: "map", IPv4: "192.0.2.5", Enabled: true},
	}}
	matcher, err := m.Build(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var upstream atomic.Int32
	system := fixedAnswers("192.0.2.10", "2001:db8::1")
	rules := directRules(samplePolicy{matcher}, func(ctx context.Context, packet []byte) []byte {
		upstream.Add(1)
		return system(ctx, packet)
	})
	if reply := rules(t.Context(), netip.MustParseAddr("203.0.113.8"), dnsQuery(t, "test.example", dnsmessage.TypeA)); reply != nil {
		t.Fatal("意外处理外网请求")
	}
	port := startTestRelay(t, rules)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	for _, proto := range []string{"udp", "tcp"} {
		query := func(name string, kind dnsmessage.Type) []byte {
			return plainQuery(ctx, proto, net.JoinHostPort("127.0.0.1", port), dnsQuery(t, name, kind))
		}
		checkIP(t, query("cdn.img.example", dnsmessage.TypeA), "192.0.2.5")
		checkIP(t, query("img.example", dnsmessage.TypeA), "192.0.2.10")
		checkIP(t, query("login.ads.example", dnsmessage.TypeAAAA), "2001:db8::1")
		var msg dnsmessage.Message
		if err := msg.Unpack(query("ads.example", 65)); err != nil || msg.RCode != dnsmessage.RCodeNameError {
			t.Fatal(msg, err)
		}
		if err := msg.Unpack(query("cdn.img.example", dnsmessage.TypeAAAA)); err != nil || msg.RCode != dnsmessage.RCodeSuccess || len(msg.Answers) != 0 {
			t.Fatal(msg, err)
		}
	}
	if upstream.Load() != 4 {
		t.Fatal("系统上游调用次数异常", upstream.Load())
	}
}
