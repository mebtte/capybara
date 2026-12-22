package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCoreDNS(t *testing.T) {
	c := coreExample()
	empty := runtimeTemplate(t, c)
	if len(empty["x-dns-egress"].(map[string]any)) != 0 || empty["listeners"] != nil ||
		empty["sub-rules"].(map[string]any)["dns-upstream"] != nil {
		t.Fatal("未配置设备代理时应保留空映射并关闭 DNS 隧道")
	}
	c.Devices = []Device{{Mode: "smart", Target: "s1"}, {Mode: "global", Target: "g1"}, {Mode: "smart", Target: "g1"}}
	data, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		DNS struct {
			Listen    string
			Enhanced  string   `json:"enhanced-mode"`
			Bootstrap []string `json:"proxy-server-nameserver"`
		}
		Listeners []struct {
			Name, Type, Listen, Target, Rule string
			Port                             int
			Network                          []string
		}
		Egress map[string]string `json:"x-dns-egress"`
		Groups []struct {
			Name     string
			Fallback string `json:"empty-fallback"`
		} `json:"proxy-groups"`
		Sub map[string][]string `json:"sub-rules"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.DNS.Listen != "" || cfg.DNS.Enhanced != "normal" || !reflect.DeepEqual(cfg.DNS.Bootstrap, []string{"127.0.0.1:53"}) {
		t.Fatal(cfg.DNS)
	}
	if len(cfg.Listeners) != 2 {
		t.Fatal(cfg.Listeners)
	}
	for i, target := range []string{"1.1.1.1:443", "8.8.8.8:443"} {
		l := cfg.Listeners[i]
		if l.Type != "tunnel" || l.Rule != "dns-upstream" || l.Listen != "127.0.0.1" ||
			l.Port != 19054+i || l.Target != target || !reflect.DeepEqual(l.Network, []string{"tcp"}) {
			t.Fatal(l)
		}
	}
	if !reflect.DeepEqual(cfg.Egress, map[string]string{"g1": "127.113.20.48", "s1": "127.232.188.22"}) ||
		!reflect.DeepEqual(cfg.Sub["dns-upstream"], []string{"SRC-IP-CIDR,127.113.20.48/32,dns-g1", "SRC-IP-CIDR,127.232.188.22/32,s1", "MATCH,REJECT"}) {
		t.Fatal(cfg.Egress, cfg.Sub)
	}
	if len(cfg.Groups) != 6 || cfg.Groups[2].Fallback != "DIRECT" || cfg.Groups[5].Name != "dns-g1" || cfg.Groups[5].Fallback != "REJECT" {
		t.Fatal(cfg.Groups)
	}
}

func TestCoreDNSSourceCollision(t *testing.T) {
	// 这两个出口 ID 的摘要前三个字节相同. 新增无关出口和调整设备顺序时保留分配结果.
	c := Config{}
	for _, id := range []string{"s00000000000002fe", "s0000000000000108"} {
		c.Subscriptions = append(c.Subscriptions, Subscription{ID: id, URL: "https://example.org/nodes"})
		c.Devices = append(c.Devices, Device{Mode: "global", Target: id})
	}
	check := func() {
		t.Helper()
		got := runtimeTemplate(t, c)["x-dns-egress"].(map[string]any)
		if got["s0000000000000108"] != "127.8.246.122" || got["s00000000000002fe"] != "127.8.246.123" {
			t.Fatal(got)
		}
	}
	check()
	c.Devices[0], c.Devices[1] = c.Devices[1], c.Devices[0]
	c.Subscriptions = append(c.Subscriptions, Subscription{ID: "s0000000000000001", URL: "https://example.org/nodes"})
	c.Devices = append(c.Devices, Device{Mode: "smart", Target: "s0000000000000001"})
	check()
}

// 模拟 HTTP 节点仅回显出口和 CONNECT 目标. 测试中的隧道和目标都限制在回环.
func dnsNode(t *testing.T, id string) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Error(r.Method)
			return
		}
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		var request [5]byte
		if _, err := io.ReadFull(buf, request[:]); err == nil && string(request[:]) == "probe" {
			fmt.Fprintf(conn, "%s %s", id, r.Host)
		}
	}))
	t.Cleanup(server.Close)
	return server.Listener.Addr().(*net.TCPAddr).Port
}

func TestCoreMihomoDNSTunnels(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	c := coreExample()
	c.Groups[0].Members = []Member{{Subscription: "s2", Node: "HK"}}
	c.Devices = []Device{{Mode: "smart", Target: "g1"}, {Mode: "global", Target: "s1"}, {Mode: "global", Target: "g2"}}
	cfg := runtimeTemplate(t, c)
	for _, sub := range c.Subscriptions {
		cfg["proxy-providers"].(map[string]any)["src-"+sub.ID] = coreMap{
			"type": "inline", "payload": []coreMap{{"name": sub.ID + ":HK", "type": "http", "server": "127.0.0.1", "port": dnsNode(t, sub.ID)}},
		}
	}
	for _, name := range []string{"domain-cn", "ip-cn"} {
		rule := cfg["rule-providers"].(map[string]any)[name].(map[string]any)
		rule["type"] = "file"
		delete(rule, "url")
	}
	var listeners []net.Listener
	for i, item := range cfg["listeners"].([]any) {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners = append(listeners, l)
		item.(map[string]any)["port"] = l.Addr().(*net.TCPAddr).Port
		item.(map[string]any)["target"] = fmt.Sprintf("127.0.0.1:%d", i+1)
	}
	for _, l := range listeners {
		l.Close()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dns := cfg["dns"]
	api, _ := launchLocalCore(ctx, t, binary, dir, c, cfg)
	// 通用启动工具会移除 DNS 配置. 通过实际重载恢复生产环境的内部解析器.
	cfg["dns"] = dns
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	egress := cfg["x-dns-egress"].(map[string]any)
	base := cfg["sub-rules"].(map[string]any)["dns-upstream"].([]any)
	for _, test := range []struct{ target, want string }{{"", ""}, {"g1", "s2"}, {"s1", "s1"}, {"g2", ""}} {
		src := "127.0.0.1"
		if test.target != "" {
			src = egress[test.target].(string)
			if runtime.GOOS == "darwin" {
				// macOS 默认只有 .1. 逐个将真实出口的匹配地址临时映射到 .1 后重载.
				var rules []string
				for _, v := range base {
					rules = append(rules, strings.Replace(v.(string), src+"/32", "127.0.0.1/32", 1))
				}
				cfg["sub-rules"].(map[string]any)["dns-upstream"] = rules
				writeRuntime(t, dir, cfg)
				reloadLocalCore(ctx, t, api)
				src = "127.0.0.1"
			}
		}
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(src)}}
		for i, l := range listeners {
			conn, err := d.DialContext(ctx, "tcp4", l.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			conn.SetDeadline(time.Now().Add(2 * time.Second))
			conn.Write([]byte("probe"))
			msg, err := io.ReadAll(io.LimitReader(conn, 128))
			conn.Close()
			want := test.want
			if want != "" {
				want += fmt.Sprintf(" 127.0.0.1:%d", i+1)
			}
			if string(msg) != want {
				t.Fatalf("出口 %q 返回 %q, 期望 %q: %v", test.target, msg, want, err)
			}
		}
	}
}
