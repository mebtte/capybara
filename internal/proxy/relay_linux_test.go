package proxy

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"capybara/internal/proxy/dnsrelay"
	"golang.org/x/net/dns/dnsmessage"
)

// 仅在独立网络命名空间内运行正式端口和临时测试证书. 模拟节点直接终止 TLS,
// 保留真实 Mihomo 的 CONNECT 目标和代理 DNS 客户端的证书校验.
func TestPlatformDNSRelay(t *testing.T) {
	core := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if core == "" {
		t.Skip("requires a verified local Mihomo package")
	}
	if os.Getenv("CAPYBARA_RELAY_TEST_BIN") == "" {
		bin, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		abs, err := filepath.Abs(core)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(abs, filepath.Join(dir, "mihomo")); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CAPYBARA_RELAY_TEST_BIN", bin)
		platformNetTest(t, dir, `ip link set lo up
exec "$CAPYBARA_RELAY_TEST_BIN" -test.run '^TestPlatformDNSRelay$' -test.v`)
		return
	}
	if ifaces, err := net.Interfaces(); err != nil || len(ifaces) != 1 || ifaces[0].Name != "lo" {
		t.Fatal("需要仅有回环接口的隔离环境", err)
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "data")
	if err := directory(home); err != nil {
		t.Fatal(err)
	}
	if err := seedRules(home); err != nil {
		t.Fatal(err)
	}
	system := startRelaySystemDNS(t)
	cert := relayCertificate(t, root)
	c := coreExample()
	c.Groups[0].Members = []Member{{Subscription: "s2", Node: "HK"}}
	c.Devices = []Device{{Mode: "global", Target: "s1"}, {Mode: "smart", Target: "g1"}, {Mode: "global", Target: "g2"}}
	cfg := runtimeTemplate(t, c)
	delete(cfg, "tproxy-port")
	cfg["log-level"] = "warning"
	for i, sub := range c.Subscriptions {
		port := startRelayNode(t, cert, byte(i+1))
		cfg["proxy-providers"].(map[string]any)["src-"+sub.ID] = coreMap{
			"type": "inline", "payload": []coreMap{{"type": "http", "name": sub.ID + ":HK", "server": "127.0.0.1", "port": port}},
		}
	}
	for _, name := range []string{"domain-cn", "ip-cn"} {
		rule := cfg["rule-providers"].(map[string]any)[name].(map[string]any)
		rule["type"] = "file"
		delete(rule, "url")
	}
	writeRuntime(t, home, cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, root+"/mihomo", "-d", home)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Wait() })
	clients := map[string]string{"127.0.0.2": "global-s1", "127.0.0.3": "smart-g1", "127.0.0.4": "global-g2"}
	publish := func() {
		t.Helper()
		data, err := json.Marshal(coreMap{"clients": clients, "egress": cfg["x-dns-egress"], "local": []string{"+.lan"}, "secret": c.Secret})
		if err != nil {
			t.Fatal(err)
		}
		if err := atomicWrite(root+"/dns.json", data, false); err != nil {
			t.Fatal(err)
		}
		if err := atomicWrite(root+"/applied", []byte("ready"), false); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	done := make(chan error, 1)
	go func() { done <- dnsrelay.RunAt(ctx, root, root) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for {
		var rules coreRulesStatus
		if coreReady(ctx, c) && localController(c).call(ctx, http.MethodGet, "/providers/rules", &rules) && rules.Providers["domain-cn"].RuleCount > 0 {
			if l, err := net.DialTimeout("tcp4", "127.0.0.1:19053", time.Second); err == nil {
				l.Close()
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("等待测试内核和 DNS 超时")
		case <-time.After(50 * time.Millisecond):
		}
	}
	// 同一公网域名在两个代理出口和空分组分别得到不同地址.
	check := func(src byte, domain string, want byte) {
		t.Helper()
		query := dnsmessage.Message{Header: dnsmessage.Header{ID: 42, RecursionDesired: true}, Questions: []dnsmessage.Question{
			{Name: dnsmessage.MustNewName(domain + "."), Class: dnsmessage.ClassINET, Type: dnsmessage.TypeA},
		}}
		data, err := query.Pack()
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, src)}, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 19053})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(9 * time.Second))
		if _, err := conn.Write(data); err != nil {
			t.Fatal(err)
		}
		var buf [512]byte
		n, err := conn.Read(buf[:])
		var answer dnsmessage.Message
		if err != nil || answer.Unpack(buf[:n]) != nil || !answer.Response || answer.ID != 42 || len(answer.Answers) != 1 ||
			answer.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{192, 0, 2, want} {
			t.Fatalf("源 .%d 域名 %s 期望 .%d, 收到 %+v, %v", src, domain, want, answer, err)
		}
	}
	// 模拟系统 DoH 未安装、启用、停用. 同一出口始终独立解析, 直连域名和空组跟随 dnsmasq.
	for i, address := range []uint32{99, 88, 99} {
		system.address.Store(address)
		check(2, "www.google.com", 1)
		check(3, "www.google.com", 2)
		check(4, "www.google.com", byte(address))
		check(3, "www.baidu.com", byte(address))
		check(2, "router.lan", byte(address))
		if system.truncated.Load() != uint32(i+1) || system.retries.Load() != uint32(i+1) {
			t.Fatalf("第 %d 次切换后, UDP 截断 %d 次, TCP 重试 %d 次", i+1, system.truncated.Load(), system.retries.Load())
		}
	}
	clients["127.0.0.2"] = "global-g1"
	publish()
	check(2, "www.google.com", 2)
}

func relayCertificate(t *testing.T, root string) tls.Certificate {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"cloudflare-dns.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "test.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", path)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
}

func relayDNSAnswer(query []byte, last byte) []byte {
	var m dnsmessage.Message
	if m.Unpack(query) != nil || len(m.Questions) != 1 {
		return nil
	}
	q := m.Questions[0]
	m.Response = true
	m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, last}}}}
	data, _ := m.Pack()
	return data
}

func startRelayNode(t *testing.T, cert tls.Certificate, last byte) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "1.1.1.1:443" && r.Host != "cloudflare-dns.com:443" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		tunnel := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
		defer tunnel.Close()
		req, err := http.ReadRequest(bufio.NewReader(tunnel))
		if err != nil {
			t.Error(err)
			return
		}
		defer req.Body.Close()
		if req.Host != "cloudflare-dns.com" || req.URL.Path != "/dns-query" {
			t.Error(req.Host, req.URL)
			return
		}
		query, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			return
		}
		reply := relayDNSAnswer(query, last)
		fmt.Fprintf(tunnel, "HTTP/1.1 200 OK\r\nContent-Type: application/dns-message\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", len(reply))
		tunnel.Write(reply)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

type relaySystemDNS struct {
	address, truncated, retries atomic.Uint32
}

// 模拟 dnsmasq 双协议端口. 对 router.lan 的 UDP 查询返回截断标志, 强制通过 TCP 获取完整记录.
func startRelaySystemDNS(t *testing.T) *relaySystemDNS {
	t.Helper()
	system := new(relaySystemDNS)
	system.address.Store(99)
	udp, err := net.ListenPacket("udp4", "127.0.0.1:53")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close() })
	go func() {
		var buf [1500]byte
		for {
			n, peer, err := udp.ReadFrom(buf[:])
			if err != nil {
				return
			}
			var query dnsmessage.Message
			if query.Unpack(buf[:n]) != nil || len(query.Questions) != 1 {
				continue
			}
			var reply []byte
			if query.Questions[0].Name.String() == "router.lan." {
				query.Response, query.Truncated = true, true
				reply, _ = query.Pack()
				system.truncated.Add(1)
			} else {
				reply = relayDNSAnswer(buf[:n], byte(system.address.Load()))
			}
			udp.WriteTo(reply, peer)
		}
	}()
	l, err := net.Listen("tcp4", "127.0.0.1:53")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(time.Second))
			var size [2]byte
			if _, err := io.ReadFull(conn, size[:]); err == nil {
				data := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(conn, data); err == nil {
					system.retries.Add(1)
					reply := relayDNSAnswer(data, byte(system.address.Load()))
					conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(reply))), reply...))
				}
			}
			conn.Close()
		}
	}()
	return system
}
