package dnsrelay

import (
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func dnsQuery(t *testing.T, domain string, kind dnsmessage.Type) []byte {
	t.Helper()
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{ID: 43, RecursionDesired: true},
		Questions: []dnsmessage.Question{{
			Name: dnsmessage.MustNewName(domain + "."), Type: kind, Class: dnsmessage.ClassINET,
		}},
	}
	data, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func fixedAnswers(ip4, ip6 string) exchange {
	return func(ctx context.Context, packet []byte) []byte {
		var m dnsmessage.Message
		if m.Unpack(packet) != nil || len(m.Questions) != 1 || m.Response {
			return nil
		}
		q := m.Questions[0]
		rr := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class}}
		switch q.Type {
		case dnsmessage.TypeA:
			rr.Body = &dnsmessage.AResource{A: netip.MustParseAddr(ip4).As4()}
		case dnsmessage.TypeAAAA:
			rr.Body = &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr(ip6).As16()}
		default:
			return nil
		}
		m.Response, m.Answers = true, []dnsmessage.Resource{rr}
		reply, _ := m.Pack()
		return reply
	}
}

func checkIP(t *testing.T, data []byte, want string) {
	t.Helper()
	var m dnsmessage.Message
	if err := m.Unpack(data); err != nil || !m.Response || m.ID != 43 || len(m.Answers) != 1 || m.RCode != dnsmessage.RCodeSuccess {
		t.Fatalf("expected %s, got %+v %v", want, m.Header, err)
	}
	var got netip.Addr
	switch a := m.Answers[0].Body.(type) {
	case *dnsmessage.AResource:
		got = netip.AddrFrom4(a.A)
	case *dnsmessage.AAAAResource:
		got = netip.AddrFrom16(a.AAAA)
	}
	if got.String() != want {
		t.Fatalf("%s returned %s, want %s", m.Questions[0].Name.String(), got, want)
	}
}

// 两条回环隧道共用同一 HTTPS 主机名. 第一家上游不可用时, 第二家仍须使用本出口的连接池.
func encryptedExit(t *testing.T, answers exchange) exchange {
	t.Helper()
	var failed atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/dns-message" ||
			req.Header.Get("Accept") != "application/dns-message" {
			t.Error("wrong DoH request")
		}
		if req.URL.Path == "/down" {
			failed.Store(true)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if req.URL.Path != "/dns-query" || !failed.Load() {
			t.Error("unexpected endpoint order")
		}
		data, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(answers(req.Context(), data))
	}))
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	tunnel := srv.Listener.Addr().String()
	run, closeIdle := remote(net.IPv4(127, 0, 0, 1), []upstream{
		{"https://example.com/down", tunnel}, {"https://example.com/dns-query", tunnel},
	}, roots)
	t.Cleanup(closeIdle)
	return run
}

func TestResolveEgressUDP(t *testing.T) {
	first := encryptedExit(t, fixedAnswers("192.0.2.1", "2001:db8::1"))
	second := encryptedExit(t, fixedAnswers("192.0.2.2", "2001:db8::2"))
	// dnsmasq 在未安装和停用 DoH 时模拟受污染的 A/AAAA, 启用时返回另一组地址.
	for _, tc := range []struct{ state, ip4, ip6 string }{
		{"absent", "31.13.92.37", "2001::1"}, {"enabled", "192.0.2.3", "2001:db8::3"}, {"disabled", "31.13.92.37", "2001::1"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			client := netip.MustParseAddr("127.0.0.1")
			other := netip.MustParseAddr("2001:db8::123")
			var systemCalls atomic.Int32
			system := fixedAnswers(tc.ip4, tc.ip6)
			r := resolver{
				clients: map[netip.Addr]string{client: "global-s1", other: "smart-g2"},
				exits:   map[string]exchange{"s1": first, "g2": second},
				direct:  domainSet([]string{"direct.example"}, false),
				system: func(ctx context.Context, data []byte) []byte {
					systemCalls.Add(1)
					return system(ctx, data)
				},
				empty: func(context.Context, string) bool { return false },
			}
			port := startTestRelay(t, func(ctx context.Context, from netip.Addr, data []byte) []byte {
				return r.resolve(ctx, from, data, nil)
			})
			conn := dialRelay(t, "udp", client.String(), port)
			for _, record := range []struct {
				kind         dnsmessage.Type
				a, b, system string
			}{
				{dnsmessage.TypeA, "192.0.2.1", "192.0.2.2", tc.ip4},
				{dnsmessage.TypeAAAA, "2001:db8::1", "2001:db8::2", tc.ip6},
			} {
				query := dnsQuery(t, "www.google.com", record.kind)
				if _, err := conn.Write(query); err != nil {
					t.Fatal(err)
				}
				var buf [512]byte
				n, err := conn.Read(buf[:])
				if err != nil {
					t.Fatal(err)
				}
				checkIP(t, buf[:n], record.a)
				checkIP(t, r.resolve(t.Context(), other, query, nil), record.b)
				direct := dnsQuery(t, "direct.example", record.kind)
				checkIP(t, r.resolve(t.Context(), other, direct, nil), record.system)
			}
			if systemCalls.Load() != 2 {
				t.Fatal("unexpected system lookups", systemCalls.Load())
			}
		})
	}
}

func TestResolvePolicy(t *testing.T) {
	smart, global := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("192.0.2.11")
	const local, exit = "192.0.2.1", "192.0.2.2"
	r := resolver{
		clients: map[netip.Addr]string{smart: "smart-s1", global: "global-s1"},
		exits:   map[string]exchange{"s1": fixedAnswers(exit, "")},
		system:  fixedAnswers(local, ""),
		local:   domainSet([]string{"host.example", "+.lan", "+.in-addr.arpa"}, true),
		direct:  domainSet([]string{"*.direct.example", "both.example", "192.0.2.10", "192.0.2.0/24"}, false),
		proxy:   domainSet([]string{"proxy.cn", "both.example"}, false),
	}
	cn := func(name string) bool { return strings.HasSuffix(name, ".cn") }
	for _, tc := range []struct{ name, smart, global string }{
		{"printer", local, local}, {"router.lan", local, local}, {"Host.Example", local, local},
		{"sub.host.example", exit, exit}, {"direct.example", local, exit}, {"a.direct.example", local, exit},
		{"both.example", local, exit}, {"www.cn", local, exit}, {"sub.proxy.cn", exit, exit},
		{"10.2.0.192.in-addr.arpa", local, local}, {"notdirect.example", exit, exit}, {"192.0.2.10", exit, exit},
	} {
		query := dnsQuery(t, tc.name, dnsmessage.TypeA)
		checkIP(t, r.resolve(t.Context(), smart, query, cn), tc.smart)
		checkIP(t, r.resolve(t.Context(), global, query, cn), tc.global)
	}
}

func TestResolveFailure(t *testing.T) {
	client := netip.MustParseAddr("192.0.2.10")
	query := dnsQuery(t, "www.youtube.com", dnsmessage.TypeA)
	wrong := dnsQuery(t, "other.example", dnsmessage.TypeA)
	send := fixedAnswers("192.0.2.123", "")
	calls, empty := 0, false
	r := resolver{
		clients: map[netip.Addr]string{client: "global-g1"},
		exits:   map[string]exchange{},
		system: func(ctx context.Context, data []byte) []byte {
			calls++
			return send(ctx, data)
		},
		empty: func(ctx context.Context, target string) bool { return empty && target == "g1" },
	}
	invalid := send(t.Context(), query)
	invalid[1]++
	for _, packet := range [][]byte{nil, query, invalid, send(t.Context(), wrong)} {
		r.exits["g1"] = func(context.Context, []byte) []byte { return packet }
		for _, src := range []netip.Addr{client, netip.MustParseAddr("192.0.2.11")} {
			var got dnsmessage.Message
			if got.Unpack(r.resolve(t.Context(), src, query, nil)) != nil || !got.Response || got.ID != 43 ||
				got.RCode != dnsmessage.RCodeServerFailure || calls != 0 {
				t.Fatal("unexpected fallback", got.Header, calls)
			}
		}
	}
	for _, bad := range [][]byte{nil, query[:11], invalid} {
		if data := r.resolve(t.Context(), client, bad, nil); data != nil {
			t.Fatal("answered invalid query", bad)
		}
	}
	// 只有控制器确认分组为空, 才允许同一设备回到 dnsmasq.
	empty = true
	r.exits["g1"] = fixedAnswers("192.0.2.124", "")
	checkIP(t, r.resolve(t.Context(), client, query, nil), "192.0.2.123")
	empty = false
	checkIP(t, r.resolve(t.Context(), client, query, nil), "192.0.2.124")
	if calls != 1 {
		t.Fatal("expected one system query", calls)
	}
}
