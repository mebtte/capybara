package proxy

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/doh"
)

// 内核仍使用正式凭据, 监听端口替换成测试运行期间分配的回环端口.
type localFeedProxy struct{ address, secret string }

func (p localFeedProxy) LockDoHOutlets(_ context.Context, ids []string, _ bool) (map[string]*url.URL, func(), error) {
	out := map[string]*url.URL{}
	for _, id := range ids {
		u := doh.ProxyURL(p.secret, id)
		u.Host = p.address
		out[id] = u
	}
	return out, func() {}, nil
}

// HTTP 出站用 CONNECT 请求建立隧道. 测试节点直接返回带出口标记的规则, 限定目标和路径.
func feedNode(t *testing.T, id string) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "feed.invalid:8080" {
			http.Error(w, "wrong host", http.StatusNotFound)
			return
		}
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		req, err := http.ReadRequest(buf.Reader)
		if err != nil || req.Method != http.MethodGet || req.URL.RequestURI() != "/ads.txt?key=test" || req.Header.Get("Proxy-Authorization") != "" {
			t.Error("规则请求或代理凭据隔离异常", err)
			return
		}
		body := "||" + id + ".example^\n"
		fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	}))
	t.Cleanup(server.Close)
	return server.Listener.Addr().(*net.TCPAddr).Port
}

func TestCoreMihomoDNSFeeds(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	c := coreExample()
	c.Relay = cmp.Or(relayDigest(), strings.Repeat("1", 64))
	c.Rules = Rules{}
	const first, second, group, empty = "s1111111111111111", "s2222222222222222", "g1111111111111111", "g2222222222222222"
	c.Subscriptions[0].ID, c.Subscriptions[1].ID = first, second
	c.Groups = []Group{
		{ID: group, Strategy: "fallback", Members: []Member{{Subscription: second, All: true}}},
		{ID: empty, Strategy: "url-test"},
	}
	cfg, addr, _ := localHTTPProxy(t, c)
	for _, sub := range c.Subscriptions {
		provider := cfg["proxy-providers"].(map[string]any)["src-"+sub.ID].(coreMap)
		provider["payload"].([]coreMap)[0]["port"] = feedNode(t, sub.ID)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dns := cfg["dns"]
	api, _ := launchLocalCore(ctx, t, binary, dir, c, cfg)
	cfg["dns"] = dns
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	proxy := localFeedProxy{addr, c.Secret}
	s := dnsrules.Subscription{Name: "规则库", Enabled: true, Action: "block", Format: "auto", URL: "http://feed.invalid:8080/ads.txt?key=test"}
	for target, want := range map[string]string{first: first, group: second, empty: ""} {
		s.Target = target
		result, _, err := dnsrules.Fetch(ctx, proxy, s)
		if want == "" {
			if err == nil {
				t.Fatal("空分组应拒绝规则下载")
			}
			continue
		}
		if err != nil || len(result) != 1 || result[0].Name != want+".example" {
			t.Fatal(target, result, err)
		}
	}
}
