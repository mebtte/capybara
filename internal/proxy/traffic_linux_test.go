package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"capybara/internal/proxy/meter"
)

// 在独立命名空间内运行实际内核及控制器. 用同名节点验证选路切换和不同来源的真实双向计数.
func TestPlatformTraffic(t *testing.T) {
	core := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if core == "" {
		t.Skip("requires a verified local Mihomo package")
	}
	if os.Getenv("CAPYBARA_METER_CHILD") == "" {
		bin, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("CAPYBARA_METER_CHILD", bin)
		platformNetTest(t, t.TempDir(), `ip link set lo up
ip addr add 203.0.113.10/32 dev lo
exec "$CAPYBARA_METER_CHILD" -test.run '^TestPlatformTraffic$' -test.v`)
		return
	}
	if ifaces, err := net.Interfaces(); err != nil || len(ifaces) != 1 || ifaces[0].Name != "lo" {
		t.Fatal("需要独立网络命名空间", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	root, _ := os.Getwd()
	dir := filepath.Join(root, "run")
	home := filepath.Join(root, "data")
	for _, d := range []string{dir, home} {
		if err := directory(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := seedRules(home); err != nil {
		t.Fatal(err)
	}
	write := func(file string, data any) {
		t.Helper()
		b, err := json.Marshal(data)
		if err != nil || os.WriteFile(filepath.Join(dir, file), b, 0600) != nil {
			t.Fatal(file, err)
		}
	}
	const a, b, g = "s0123456789abcdef", "sfedcba9876543210", "g0123456789abcdef"
	const mac1, mac2 = "02:00:00:00:00:01", "02:00:00:00:00:02"
	var switchSub atomic.Bool
	node := meterNode(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := "HK"
		if r.URL.Path == "/"+a && switchSub.Load() {
			name = "other"
		}
		json.NewEncoder(w).Encode(coreMap{"proxies": []coreMap{{"type": "http", "name": name, "server": "203.0.113.10", "port": node}}})
	}))
	defer origin.Close()
	c := Config{Enabled: true, Version: recommended, Secret: randomHex(32), Relay: relayDigest(),
		Subscriptions: []Subscription{{ID: a, Name: "A", URL: origin.URL + "/" + a}, {ID: b, Name: "B", URL: origin.URL + "/" + b}},
		Groups:        []Group{{ID: g, Name: "组", Strategy: "fallback", Members: []Member{{Subscription: a, Node: "HK"}, {Subscription: b, Node: "HK"}}}},
		Devices:       []Device{{MAC: mac1, Mode: "global", Target: g}, {MAC: mac2, Mode: "smart", Target: b}}, Rules: Rules{UpdateTarget: g}, ProgramUpdateTarget: b}
	cfg := runtimeTemplate(t, c)
	cfg["port"] = 19100
	delete(cfg, "tproxy-port")
	cfg["log-level"] = "warning"
	cfg["rules"] = []string{"SUB-RULE,(SRC-IP-CIDR,127.0.0.2/32),global-" + g, "SUB-RULE,(SRC-IP-CIDR,127.0.0.3/32),smart-" + b, "MATCH,REJECT"}
	for _, v := range cfg["proxy-providers"].(map[string]any) {
		v.(map[string]any)["health-check"].(map[string]any)["url"] = origin.URL + "/probe"
	}
	for name, v := range cfg["rule-providers"].(map[string]any) {
		v.(map[string]any)["url"] = origin.URL + "/" + name
	}
	write("meter.in", coreMap{"template": strings.Repeat("1", 64), "config": cfg, "names": map[string]string{a: "A", b: "B"}, "pairs": []string{mac1 + " . 127.0.0.2", mac2 + " . 127.0.0.3"}})
	if err := meter.Prepare(ctx, dir); err != nil {
		t.Fatal(err)
	}
	write("applied", true)
	write("lock", true)
	cmd := exec.CommandContext(ctx, core, "-d", home, "-f", dir+"/meter.out")
	cmd.Env = append(os.Environ(), "SAFE_PATHS="+dir+"/picked")
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Wait() })
	api := localController(c)
	go meter.Watch(ctx, root, dir)
	await := func(group, want string) {
		t.Helper()
		var state struct {
			Now string
			All []string
		}
		deadline := time.Now().Add(7 * time.Second)
		for !api.call(ctx, "GET", "/proxies/"+group, &state) || state.Now != want {
			if time.Now().After(deadline) {
				t.Fatalf("%s 当前 %+v 期望 %s", group, state, want)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	group1 := "meter-020000000001-" + g
	await(group1, "picked-"+a+":HK")
	await("meter-020000000002-"+b, "picked-"+b+":HK")
	await("meter-dns-dns-"+g, "picked-"+a+":HK")
	await("meter-rules-rule-update", "picked-"+a+":HK")
	await("meter-update-"+b, "picked-"+b+":HK")
	read := func() map[meter.Key]meter.Counter {
		s, err := meter.Read(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		out := map[meter.Key]meter.Counter{}
		for _, entry := range s.Counts {
			out[entry.Key] = entry
		}
		return out
	}
	probe := func(address, source, sub string) {
		t.Helper()
		before := read()
		dial := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(address)}}
		client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "127.0.0.1:19100"}), DialContext: dial.DialContext, DisableKeepAlives: true}}
		resp, err := client.Get("http://192.0.2.60/probe")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 204 {
			t.Fatal(resp.StatusCode)
		}
		after := read()
		key := meter.Key{Source: source, Subscription: sub}
		if after[key].Upload <= before[key].Upload || after[key].Download <= before[key].Download {
			t.Fatalf("计数未增加 %+v", after)
		}
		for k, r := range after {
			if k.Source != "test" && k != key && (r.Upload > before[k].Upload+120 || r.Download > before[k].Download+120) {
				t.Fatalf("其它来源发生变化 %+v", r)
			}
		}
	}
	probe("127.0.0.2", mac1, a)
	probe("127.0.0.3", mac2, b)
	// 通过正式 DNS 隧道和认证更新入口发送探测, 分别验证卡皮巴拉的两个计数来源.
	dns := cfg["x-dns-egress"].(map[string]any)[g].(string)
	dial := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(dns)}}
	conn, err := dial.DialContext(ctx, "tcp4", "127.0.0.1:19054")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	fmt.Fprint(conn, "GET /probe HTTP/1.1\r\nHost: test\r\n\r\n")
	answer, err := io.ReadAll(conn)
	conn.Close()
	if err != nil || !strings.Contains(string(answer), "204 No Content") {
		t.Fatal("DNS 隧道探测", err)
	}
	probeHTTPProxy(t, programProxyURL(c).Host, programProxyURL(c).User, "github.com:443", "meter")
	if err := api.act(ctx, c, "refresh-rules", ""); err != nil {
		t.Fatal(err)
	}
	counts := read()
	for source, id := range map[string]string{"test": a, "dns": a, "update": b, "rules": a} {
		if count := counts[meter.Key{Source: source, Subscription: id}]; count.Upload == 0 || count.Download == 0 {
			t.Fatalf("缺少 %s 的上下行计数 %+v", source, counts)
		}
	}
	switchSub.Store(true)
	if err := api.act(ctx, c, "refresh", a); err != nil {
		t.Fatal(err)
	}
	await(group1, "picked-"+b+":HK")
	probe("127.0.0.2", mac1, b)
	if err := meter.Shutdown(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if len(read()) == 0 {
		t.Fatal("停用时未保留最终统计")
	}
}

// 测试地址位于 lo, 使用单播测试网段确保内核对出站 socket 应用 routing-mark.
func meterNode(t *testing.T) int {
	l, err := net.Listen("tcp4", "203.0.113.10:0")
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprint(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		if r.Host == "github.com:443" {
			var input [5]byte
			if _, err := io.ReadFull(buf.Reader, input[:]); err == nil && string(input[:]) == "probe" {
				fmt.Fprint(conn, "meter ", r.Host)
			}
			return
		}
		req, err := http.ReadRequest(buf.Reader)
		if err != nil {
			return
		}
		defer req.Body.Close()
		if req.URL.Path == "/probe" {
			fmt.Fprint(conn, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
			return
		}
		data, _ := initialRules.ReadFile("rules" + req.URL.Path + ".mrs")
		fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(data))
		conn.Write(data)
	})}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	return l.Addr().(*net.TCPAddr).Port
}
