package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestCoreNodeDNS(t *testing.T) {
	c := coreExample()
	original := runtimeTemplate(t, c)["dns"]
	c.NodeDNS = &NodeDNS{}
	if !reflect.DeepEqual(runtimeTemplate(t, c)["dns"], original) {
		t.Fatal("停用后应恢复原解析路径")
	}
	c.NodeDNS.Enabled = true
	c.Subscriptions = []Subscription{
		{ID: "s1", URL: "https://usr:pass@Sub.Test.:8443/a"},
		{ID: "s2", URL: "https://sub.test/b"},
		{ID: "s3", URL: "https://[2001:db8::1]/c"},
		{ID: "s4", URL: "https://192.0.2.1/d"},
		{ID: "s5", URL: "https://例子.test/e"},
	}
	dns := runtimeTemplate(t, c)["dns"].(map[string]any)
	local, node := []any{"127.0.0.1:53"}, []any{"127.0.2.1:19053"}
	if !reflect.DeepEqual(dns["nameserver"], local) || !reflect.DeepEqual(dns["default-nameserver"], local) ||
		!reflect.DeepEqual(dns["proxy-server-nameserver"], node) || dns["direct-nameserver"] != nil ||
		!reflect.DeepEqual(dns["nameserver-policy"], map[string]any{"sub.test": node, "xn--fsqu00a.test": node}) {
		t.Fatal(dns)
	}
	for _, host := range []string{"+.example.org", "*.example.org", "a.test,b.test", ".example.org"} {
		c.Subscriptions[0].URL = "https://" + host + "/"
		if _, err := buildConfig(c); err == nil {
			t.Fatal("应拒绝可扩展策略匹配范围的主机名", host)
		}
	}
}

// 核对每个解析器收到的域名和次数. 正常返回回环地址, 故障时模拟上游解析失败.
func testCoreResolver(t *testing.T, wanted map[string]*atomic.Int32, offline bool) string {
	t.Helper()
	s, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { s.Close(); <-done })
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, peer, err := s.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || len(m.Questions) != 1 {
				t.Error("解析器收到异常请求")
				continue
			}
			q := m.Questions[0]
			name := strings.ToLower(q.Name.String())
			m.Response, m.RecursionAvailable = true, true
			if count := wanted[name]; count == nil {
				t.Error("域名使用了错误的解析器", name, s.LocalAddr())
				m.RCode = dnsmessage.RCodeServerFailure
			} else if offline {
				count.Add(1)
				m.RCode = dnsmessage.RCodeServerFailure
			} else if q.Type == dnsmessage.TypeA {
				count.Add(1)
				m.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class},
					Body:   &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}},
				}}
			}
			raw, _ := m.Pack()
			s.WriteTo(raw, peer)
		}
	}()
	return s.LocalAddr().String()
}

func TestCoreMihomoNodeDNS(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	var downloads, subQueries, nodeQueries, siteQueries atomic.Int32
	nodeResolver := testCoreResolver(t, map[string]*atomic.Int32{"sub.test.": &subQueries, "node.test.": &nodeQueries}, false)
	system := testCoreResolver(t, map[string]*atomic.Int32{"site.sub.test.": &siteQueries}, false)
	node := dnsNode(t, "s1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/site" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		downloads.Add(1)
		json.NewEncoder(w).Encode(coreMap{"proxies": []coreMap{{
			"name": "local", "type": "http", "server": "node.test", "port": node,
		}}})
	}))
	t.Cleanup(server.Close)
	c := Config{Version: recommended, Enabled: true, Secret: "secret", NodeDNS: &NodeDNS{Enabled: true},
		Subscriptions: []Subscription{{ID: "s1", URL: strings.Replace(server.URL, "127.0.0.1", "sub.test", 1) + "/sub"}}}
	// 仅替换配置中的两个监听地址, 保留模板生成的 DNS 策略和出口选择.
	template, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	var cfg coreMap
	raw := strings.NewReplacer(nodeDNSServer, nodeResolver, "127.0.0.1:53", system).Replace(string(template))
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	provider := cfg["proxy-providers"].(map[string]any)["src-s1"].(map[string]any)
	provider["health-check"], provider["interval"] = coreMap{"enable": false}, 1
	cfg["rules"] = []string{"DOMAIN,site.sub.test,DIRECT", "MATCH,s1"}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	api, client := launchLocalCore(ctx, t, binary, dir, c, cfg)
	if downloads.Load() < 1 || subQueries.Load() < 1 {
		t.Fatal("首次获取订阅时应使用节点 DNS")
	}
	for downloads.Load() < 2 || subQueries.Load() < 2 {
		select {
		case <-ctx.Done():
			t.Fatal("缺少自动更新请求", downloads.Load(), subQueries.Load())
		case <-time.After(100 * time.Millisecond):
		}
	}
	n, previous := downloads.Load(), subQueries.Load()
	if err := api.act(ctx, c, "refresh", "s1"); err != nil || downloads.Load() <= n || subQueries.Load() <= previous {
		t.Fatal("手动更新失败", err)
	}
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(cfg["port"]))
	probeHTTPProxy(t, addr, nil, "remote.invalid:443", "s1")
	resp, err := client.Get(strings.Replace(server.URL, "127.0.0.1", "site.sub.test", 1) + "/site")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || siteQueries.Load() == 0 || nodeQueries.Load() == 0 {
		t.Fatal(resp.StatusCode, siteQueries.Load(), nodeQueries.Load())
	}
	// 重载后让专用解析器返回 SERVFAIL. 系统解析器若收到同一域名, 会直接报告错误.
	var failed atomic.Int32
	offline := testCoreResolver(t, map[string]*atomic.Int32{"sub.test.": &failed}, true)
	provider["interval"] = 0
	cfg["dns"].(map[string]any)["nameserver-policy"].(map[string]any)["sub.test"] = []string{offline}
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	n = downloads.Load()
	if err := api.act(ctx, c, "refresh", "s1"); err == nil || downloads.Load() != n || failed.Load() == 0 {
		t.Fatal("专用解析器离线时应返回更新失败", err)
	}
}
