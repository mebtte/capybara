package proxy

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"capybara/internal/doh"
	"capybara/internal/proxy/dnsrelay"
	"golang.org/x/net/dns/dnsmessage"
)

// 测试地址仅在隔离网络中通过本地路由可达. 用两台 DNS 分别模拟服务商引导和 WAN,
// 核对上游收到的名称, 避免把节点域名误发给普通引导 DNS.
func nodeTestDNS(t *testing.T, addr, want string, last byte) *atomic.Int32 {
	t.Helper()
	s, err := net.ListenPacket("udp4", addr+":53")
	if err != nil {
		t.Fatal(err)
	}
	hits := new(atomic.Int32)
	t.Cleanup(func() { s.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, peer, err := s.ReadFrom(buf)
			if err != nil {
				return
			}
			var msg dnsmessage.Message
			if msg.Unpack(buf[:n]) != nil || len(msg.Questions) != 1 {
				continue
			}
			q := msg.Questions[0]
			if q.Name.String() != want {
				t.Errorf("%s 收到意外域名 %s", addr, q.Name.String())
				continue
			}
			hits.Add(1)
			msg.Response, msg.RecursionAvailable = true, true
			if q.Type == dnsmessage.TypeA {
				msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, last}}}}
			}
			b, _ := msg.Pack()
			s.WriteTo(b, peer)
		}
	}()
	return hits
}

func TestPlatformNodeDNS(t *testing.T) {
	if os.Getenv("CAPYBARA_NODE_NS") == "" {
		bin, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("CAPYBARA_NODE_NS", bin)
		platformNetTest(t, t.TempDir(), `ip link set lo up
ip route add local 192.0.2.0/24 dev lo
exec "$CAPYBARA_NODE_NS" -test.run '^TestPlatformNodeDNS$' -test.v`)
		return
	}
	if ifaces, err := net.Interfaces(); err != nil || len(ifaces) != 1 || ifaces[0].Name != "lo" {
		t.Fatal("测试需要独立网络")
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bootstrap := nodeTestDNS(t, "192.0.2.53", "cloudflare-dns.com.", 10)
	wan := nodeTestDNS(t, "192.0.2.54", "query.example.", 3)
	system := nodeTestDNS(t, "127.0.0.1", "unexpected.", 4)
	cert := relayCertificate(t, dir)
	ln, err := tls.Listen("tcp4", "192.0.2.10:443", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	var down atomic.Bool
	var requests [2]atomic.Int32
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "cloudflare-dns.com" || r.Method != http.MethodPost {
			t.Error("DoH 地址错误", r.Host)
		}
		if r.URL.Path == "/primary" {
			requests[0].Add(1)
			w.WriteHeader(503)
			return
		}
		requests[1].Add(1)
		if down.Load() {
			w.WriteHeader(502)
			return
		}
		data, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(relayDNSAnswer(data, 2))
	})}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	config := NodeDNS{Enabled: true, Strategy: "ordered", Providers: []doh.Provider{
		{Name: "primary", URL: "https://cloudflare-dns.com/primary", Bootstrap: []string{"192.0.2.53"}},
		{Name: "secondary", URL: "https://cloudflare-dns.com/secondary", Bootstrap: []string{"192.0.2.53"}},
	}}
	write := func() {
		t.Helper()
		b, err := json.Marshal(coreMap{"config": config, "wan": []string{"127.0.0.1", "192.0.2.54"}})
		if err != nil || atomicWrite(filepath.Join(dir, "node-dns.json"), b, false) != nil {
			t.Fatal("无法发布 DNS 配置")
		}
	}
	write()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	done := make(chan error, 1)
	go func() { done <- dnsrelay.RunAt(ctx, dir, dir) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for !exists(dir + "/dns.ready") {
		if ctx.Err() != nil {
			t.Fatal("DNS 转发器未就绪")
		}
		time.Sleep(10 * time.Millisecond)
	}
	check := func(protocol string, last byte, result string) {
		t.Helper()
		checkSystemQuery(t, protocol, nodeDNSServer, last)
		if got := readNodeDNSResult(dir + "/node-dns.result"); got != result {
			t.Fatal("状态不匹配", got, result)
		}
	}
	// 此时没有 applied 和 dns.json, 对应首次加载订阅和内核热重载.
	check("tcp", 2, "doh")
	down.Store(true)
	check("udp", 0, "failed")
	if wan.Load() != 0 || bootstrap.Load() == 0 {
		t.Fatal("关闭 WAN 时解析路径异常")
	}
	config.Fallback = true
	write()
	check("udp", 3, "wan")
	down.Store(false)
	check("tcp", 2, "doh")
	if requests[0].Load() != 4 || requests[1].Load() != 4 || wan.Load() != 1 || system.Load() != 0 {
		t.Fatal("服务商重试或回退次数错误", requests[0].Load(), requests[1].Load(), wan.Load(), system.Load())
	}
}
