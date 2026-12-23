package dnsrelay

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

func TestNodeDNSSelection(t *testing.T) {
	packet := dnsQuery(t, "hk.example.com", dnsmessage.TypeA)
	h, q, _ := question(packet)
	for _, strategy := range []string{"ordered", "auto", "parallel"} {
		t.Run(strategy, func(t *testing.T) {
			var first, second, plain atomic.Int32
			var down atomic.Bool
			p := nodePolicy{
				strategy: strategy,
				servers: []exchange{
					func(context.Context, []byte) []byte {
						first.Add(1)
						return failure(h, q)
					},
					func(ctx context.Context, b []byte) []byte {
						second.Add(1)
						if down.Load() {
							return nil
						}
						return fixedAnswers("192.0.2.2", "")(ctx, b)
					},
				},
				wan: func(ctx context.Context, b []byte) []byte {
					plain.Add(1)
					return fixedAnswers("192.0.2.3", "")(ctx, b)
				},
			}
			check := func(want string, ip string) {
				t.Helper()
				reply, result := p.resolve(t.Context(), packet, h, q)
				if result != want {
					t.Fatal(result, want)
				}
				checkIP(t, reply, ip)
			}
			check("doh", "192.0.2.2")
			check("doh", "192.0.2.2")
			if second.Load() != 2 || plain.Load() != 0 || strategy == "ordered" && first.Load() != 2 || strategy == "auto" && first.Load() != 1 {
				t.Fatal("选择顺序异常", first.Load(), second.Load(), plain.Load())
			}
			down.Store(true)
			check("wan", "192.0.2.3")
			down.Store(false)
			check("doh", "192.0.2.2")
			if plain.Load() != 1 {
				t.Fatal("恢复后仍在回退")
			}
			down.Store(true)
			p.wan = nil
			reply, result := p.resolve(t.Context(), packet, h, q)
			if hdr, _ := validReply(reply, h, q); hdr.RCode != dnsmessage.RCodeServerFailure || result != "failed" {
				t.Fatal("禁用 WAN 后应返回 SERVFAIL")
			}
		})
	}
}

func TestNodeDNSNegativeAndTimeout(t *testing.T) {
	packet := dnsQuery(t, "missing.example", dnsmessage.TypeAAAA)
	h, q, _ := question(packet)
	for _, code := range []dnsmessage.RCode{dnsmessage.RCodeSuccess, dnsmessage.RCodeNameError} {
		response := h
		response.Response, response.RCode = true, code
		msg := dnsmessage.Message{Header: response, Questions: []dnsmessage.Question{q}}
		negative, _ := msg.Pack()
		p := nodePolicy{strategy: "ordered", servers: []exchange{
			func(ctx context.Context, _ []byte) []byte { <-ctx.Done(); return nil },
			func(context.Context, []byte) []byte { return negative },
		}, wan: func(context.Context, []byte) []byte { t.Fatal("空记录和 NXDOMAIN 应终止查询"); return nil }}
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		reply, result := p.resolve(ctx, packet, h, q)
		cancel()
		if result != "doh" || !slices.Equal(reply, negative) {
			t.Fatal("超时后未返回下一家有效应答")
		}
	}
}

func TestNodeDNSWANAddresses(t *testing.T) {
	local := map[netip.Addr]bool{netip.MustParseAddr("192.168.1.1"): true, netip.MustParseAddr("fe80::1"): true}
	got := wanServers([]string{"127.0.0.1", "::1", "::ffff:127.0.0.2", "0.0.0.0", "::", "192.168.1.1", "fe80::1%eth0", "host.invalid", "::ffff:192.168.1.1", "224.0.0.1", "fe80::4", "10.0.0.1", "10.0.0.1", "fe80::4%eth0", "2001:db8::4"}, local)
	if !slices.Equal(got, []string{"10.0.0.1:53", "[fe80::4%eth0]:53", "[2001:db8::4]:53"}) {
		t.Fatal(got)
	}
}

func TestNodeDNSReload(t *testing.T) {
	n := &nodeRuntime{dir: t.TempDir()}
	defer n.close()
	packet := dnsQuery(t, "node.example", dnsmessage.TypeA)
	config := doh.Default()
	config.Enabled = true
	write := func() {
		t.Helper()
		b, err := json.Marshal(map[string]any{"config": config, "wan": []string{"192.0.2.1"}})
		if err != nil || os.WriteFile(n.dir+"/tmp", b, 0600) != nil || os.Rename(n.dir+"/tmp", n.dir+"/node-dns.json") != nil {
			t.Fatal(err)
		}
	}
	write()
	p, _ := n.load()
	if p == nil || p.wan == nil {
		t.Fatal("配置加载失败")
	}
	config.Fallback = false
	p.servers = []exchange{func(context.Context, []byte) []byte { write(); return nil }}
	checkFailure := func() {
		t.Helper()
		h, _, ok := question(n.query(t.Context(), packet))
		if !ok || h.RCode != dnsmessage.RCodeServerFailure {
			t.Fatal(h)
		}
	}
	checkFailure()
	next, _ := n.load()
	if next == nil || next == p || next.wan != nil {
		t.Fatal("关闭回退后应丢弃旧上游")
	}
	next.servers = []exchange{fixedAnswers("192.0.2.3", "")}
	checkIP(t, n.query(t.Context(), packet), "192.0.2.3")
	if data, _ := os.ReadFile(n.dir + "/node-dns.result"); string(data) != "doh" {
		t.Fatal(string(data))
	}
	config.Providers[0].Target = "s1111111111111111"
	write()
	checkFailure()
	config.Providers[0].Target = ""
	config.Enabled = false
	write()
	checkFailure()
}
