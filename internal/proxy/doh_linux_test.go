package proxy

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/doh"
	"capybara/internal/layout"
	"capybara/internal/proxy/dnsrelay"
	"golang.org/x/net/dns/dnsmessage"
)

// 在独立网络命名空间中连接两个模拟节点. 本地没有服务商的引导 DNS,
// 域名和 HTTPS 请求必须经由指定出口, 由回环测试证书完成校验.
func TestPlatformSystemDoH(t *testing.T) {
	core := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if core == "" {
		t.Skip("requires a verified local Mihomo package")
	}
	if os.Getenv("CAPYBARA_DOH_TEST_BIN") == "" {
		bin, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("CAPYBARA_DOH_TEST_BIN", bin)
		platformNetTest(t, t.TempDir(), `ip link set lo up
exec "$CAPYBARA_DOH_TEST_BIN" -test.run '^TestPlatformSystemDoH$' -test.v`)
		return
	}
	if ifaces, err := net.Interfaces(); err != nil || len(ifaces) != 1 || ifaces[0].Name != "lo" {
		t.Fatal("需要独立的回环网络")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, Root)
	dns := filepath.Join(dir, layout.DoH)
	proxyRun := filepath.Join(dir, runDir)
	dohRun := filepath.Join(dir, "/var/run/capybara-doh")
	for _, path := range []string{root, dns, proxyRun, dohRun} {
		if err := directory(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := seedRules(root); err != nil {
		t.Fatal(err)
	}
	write := func(path string, value any) {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil || atomicWrite(path, body, false) != nil {
			t.Fatal(path)
		}
	}
	cert := relayCertificate(t, dir)
	const first, second, group = "s1111111111111111", "s2222222222222222", "g1111111111111111"
	c := coreExample()
	c.Relay = strings.Repeat("a", 64)
	c.Subscriptions[0].ID, c.Subscriptions[1].ID = first, second
	c.Groups = []Group{{ID: group, Strategy: "fallback", Members: []Member{{Subscription: second, All: true}}}}
	c.Rules = Rules{}
	cfg := runtimeTemplate(t, c)
	for i, sub := range c.Subscriptions {
		cfg["proxy-providers"].(map[string]any)["src-"+sub.ID] = coreMap{
			"type": "inline", "payload": []coreMap{{"type": "http", "name": sub.ID + ":HK", "server": "127.0.0.1", "port": startRelayNode(t, cert, byte(i+1))}},
		}
	}
	for _, provider := range cfg["rule-providers"].(map[string]any) {
		rule := provider.(map[string]any)
		rule["type"] = "file"
		delete(rule, "url")
	}
	write(proxyRun+"/dns.json", coreMap{"secret": c.Secret})
	write(proxyRun+"/applied", "v1")
	write(dohRun+"/active", 1)
	config := doh.Default()
	config.Enabled = true
	config.Providers = config.Providers[:2]
	config.Providers[1] = doh.Provider{Name: "custom", URL: "https://cloudflare-dns.com/dns-query", Bootstrap: []string{}, Target: first}
	publish := func(generation string) {
		write(dns+"/config.json", struct {
			doh.Config
			Generation string `json:"generation"`
		}{config, generation})
	}
	publish("first")
	checkCounters := func(generation string, queries, failures uint64) {
		t.Helper()
		conn, err := net.DialTimeout("unix", proxyRun+"/"+model.RelaySocket, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(time.Second))
		var stats model.RelayStats
		if json.NewDecoder(conn).Decode(&stats) != nil || stats.Generation != generation ||
			len(stats.Counters) != 2 || stats.Counters[0] != (model.DoHCounter{}) ||
			stats.Counters[1] != (model.DoHCounter{Queries: queries, Errors: failures}) {
			t.Fatalf("期望 %s 查询 %d 失败 %d, 得到 %+v", generation, queries, failures, stats)
		}
	}
	done := make(chan error, 1)
	go func() { done <- dnsrelay.RunAt(ctx, root, proxyRun) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for !localPortReady(ctx, 19053) {
		if ctx.Err() != nil {
			t.Fatal("DNS relay startup timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 启动顺序独立于主程序. 没有 Mihomo 时立即失败, 启动后使用同一配置重试.
	const addr = "127.0.1.2:19053"
	checkSystemQuery(t, "udp", addr, 0)
	api, _ := launchLocalCore(ctx, t, core, root, c, cfg)
	for _, network := range []string{"udp", "tcp"} {
		checkSystemQuery(t, network, addr, 1)
	}
	checkSystemQuery(t, "udp", "127.0.1.1:19053", 0)
	checkCounters("first", 3, 1)
	config.Providers[1].Target = group
	publish("group")
	checkSystemQuery(t, "udp", addr, 2)
	results, err := doh.TestWithProxies(ctx, doh.TestRequest{Providers: config.Providers[1:]}, map[string]*url.URL{group: doh.ProxyURL(c.Secret, group)})
	if err != nil || len(results) != 1 || results[0].Reason != "" || strings.Join(results[0].Addresses, ",") != "192.0.2.2" {
		t.Fatal("探测出口不一致", results, err)
	}
	checkCounters("group", 1, 0)
	if _, err := exec.LookPath("dnsmasq"); err == nil {
		cmd := exec.CommandContext(ctx, "dnsmasq", "--keep-in-foreground", "--conf-file=/dev/null", "--no-resolv", "--no-hosts", "--port=1053", "--server=127.0.1.2#19053", "--cache-size=32", "--pid-file=")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Wait() })
		for !localPortReady(ctx, 1053) {
			if ctx.Err() != nil {
				t.Fatal("dnsmasq startup timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
		// 同名重复查询由 dnsmasq 缓存应答, 只增加一次上游计数.
		checkSystemQuery(t, "udp", "127.0.0.1:1053", 2)
		checkSystemQuery(t, "udp", "127.0.0.1:1053", 2)
		checkCounters("group", 2, 0)
	}
	c.Groups[0].Members = nil
	cfg["proxy-groups"] = runtimeTemplate(t, c)["proxy-groups"]
	writeRuntime(t, root, cfg)
	reloadLocalCore(ctx, t, api)
	write(proxyRun+"/applied", "v2")
	checkSystemQuery(t, "udp", addr, 0)
	config.Providers[1].Target = first
	publish("last")
	checkSystemQuery(t, "tcp", addr, 1)
	checkCounters("last", 1, 0)
}

func checkSystemQuery(t *testing.T, network, addr string, last byte) {
	t.Helper()
	msg := dnsmessage.Message{Header: dnsmessage.Header{ID: 42, RecursionDesired: true}, Questions: []dnsmessage.Question{{
		Name: dnsmessage.MustNewName("query.example."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET,
	}}}
	raw, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout(network+"4", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if network == "tcp" {
		raw = append(binary.BigEndian.AppendUint16(nil, uint16(len(raw))), raw...)
	}
	if _, err = conn.Write(raw); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 4096)
	if network == "tcp" {
		var size uint16
		if err = binary.Read(conn, binary.BigEndian, &size); err != nil {
			t.Fatal(err)
		}
		reply = make([]byte, size)
		_, err = io.ReadFull(conn, reply)
	} else {
		var n int
		n, err = conn.Read(reply)
		reply = reply[:n]
	}
	if err != nil || msg.Unpack(reply) != nil || msg.ID != 42 || !msg.Response {
		t.Fatal(network, addr, err)
	}
	if last == 0 && msg.RCode == dnsmessage.RCodeServerFailure {
		return
	}
	if last != 0 && msg.RCode == 0 && len(msg.Answers) == 1 && msg.Answers[0].Body.(*dnsmessage.AResource).A == [4]byte{192, 0, 2, last} {
		return
	}
	t.Fatalf("%s %s 期望 .%d, 收到 %+v", network, addr, last, msg)
}
