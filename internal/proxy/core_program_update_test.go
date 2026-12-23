package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"
)

func TestCoreProgramUpdate(t *testing.T) {
	c := coreExample()
	if programProxyURL(c) != nil || slices.Contains(servicePorts(c), 19056) || runtimeTemplate(t, c)["listeners"] != nil {
		t.Fatal("直连时应释放更新端口")
	}
	c.ProgramUpdateTarget = "missing"
	if _, err := buildConfig(c); err != ErrInvalid {
		t.Fatal("出口缺失", err)
	}
	c.ProgramUpdateTarget = "s1"
	first := programProxyURL(c)
	c.ProgramUpdateTarget, c.Rules.UpdateTarget = "g1", "g1"
	c.Devices = []Device{{Mode: "smart", Target: "g1"}}
	u := programProxyURL(c)
	pw, _ := u.User.Password()
	if u.Scheme != "http" || u.Host != "127.0.0.1:19056" || !slices.Contains(servicePorts(c), 19056) ||
		pw == c.Secret || !keyPattern.MatchString(pw) || first.String() == u.String() {
		t.Fatal("更新入口地址或派生凭据异常")
	}
	cfg := runtimeTemplate(t, c)
	listeners := cfg["listeners"].([]any)
	if len(listeners) != 3 {
		t.Fatal("应保留两个 DNS 隧道")
	}
	listener := listeners[2].(map[string]any)
	user := listener["users"].([]any)[0].(map[string]any)
	if listener["type"] != "http" || listener["listen"] != u.Hostname() || listener["port"] != float64(19056) ||
		listener["rule"] != "program-update" || user["username"] != u.User.Username() || user["password"] != pw {
		t.Fatal("监听配置与更新客户端不符")
	}
	groups := map[string]map[string]any{}
	for _, entry := range cfg["proxy-groups"].([]any) {
		g := entry.(map[string]any)
		groups[g["name"].(string)] = g
	}
	if groups["g1"]["empty-fallback"] != "DIRECT" {
		t.Fatal("原设备策略已变更")
	}
	for _, name := range []string{"rule-update", "dns-g1", "program-update"} {
		if groups[name]["empty-fallback"] != "REJECT" || groups[name]["type"] != groups["g1"]["type"] ||
			groups[name]["filter"] != groups["g1"]["filter"] {
			t.Fatal(name, "分组成员, 策略或空组回退异常")
		}
	}
}

// 发送 CONNECT 后用本地节点的回显核对真实出口. Mihomo 可在评估路由规则前就返回 200.
func probeHTTPProxy(t *testing.T, addr string, user *url.Userinfo, target, want string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", target, target)
	if user != nil {
		fmt.Fprintf(conn, "Proxy-Authorization: Basic %s\r\n", base64.StdEncoding.EncodeToString([]byte(user.String())))
	}
	fmt.Fprint(conn, "\r\n")
	buf := bufio.NewReader(conn)
	resp, err := http.ReadResponse(buf, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if want == "unauthorized" {
		status := http.StatusProxyAuthRequired
		if user != nil {
			status = http.StatusForbidden
		}
		if resp.StatusCode != status {
			t.Fatal("应拒绝无效凭据", resp.Status)
		}
		return
	}
	if resp.StatusCode != 200 {
		t.Fatal(target, resp.Status)
	}
	fmt.Fprint(conn, "probe")
	data, err := io.ReadAll(io.LimitReader(buf, 128))
	if want != "" {
		want += " " + target
	}
	if string(data) != want {
		t.Fatalf("目标 %s 返回 %q, 期望 %q: %v", target, data, want, err)
	}
}

// 测试本机认证入口时, 用回环节点和离线规则库替代订阅与联网更新.
func localHTTPProxy(t *testing.T, c Config) (coreMap, string, int) {
	t.Helper()
	cfg := runtimeTemplate(t, c)
	for _, sub := range c.Subscriptions {
		cfg["proxy-providers"].(map[string]any)["src-"+sub.ID] = coreMap{
			"type": "inline", "payload": []coreMap{{"name": sub.ID + ":HK", "type": "http", "server": "127.0.0.1", "port": dnsNode(t, sub.ID)}},
		}
	}
	for _, provider := range cfg["rule-providers"].(map[string]any) {
		rule := provider.(map[string]any)
		rule["type"] = "file"
		delete(rule, "url")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	cfg["listeners"].([]any)[0].(map[string]any)["port"] = port
	return cfg, addr, port
}

func TestCoreMihomoProgramUpdate(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	c := coreExample()
	c.Rules = Rules{}
	c.Groups[0].Members = []Member{{Subscription: "s2", Node: "HK"}}
	c.ProgramUpdateTarget = "s1"
	cfg, addr, port := localHTTPProxy(t, c)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	api, _ := launchLocalCore(ctx, t, binary, dir, c, cfg)
	const release = "github.com:443"
	original := programProxyURL(c).User
	probeHTTPProxy(t, addr, nil, release, "unauthorized")
	for _, host := range []string{"api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com"} {
		probeHTTPProxy(t, addr, original, host+":443", "s1")
	}
	for _, dst := range []string{"other.github.com:443", "github.com:80", "127.0.0.1:443"} {
		probeHTTPProxy(t, addr, original, dst, "")
	}
	// 与 OpenWrt 使用相同的热重载, 核对切换出口, 成员消失和恢复直连.
	for _, id := range []string{"g1", "g2", "g3", ""} {
		c.ProgramUpdateTarget = id
		next := runtimeTemplate(t, c)
		cfg["sub-rules"], cfg["proxy-groups"] = next["sub-rules"], next["proxy-groups"]
		delete(cfg, "listeners")
		if id != "" {
			cfg["listeners"] = next["listeners"]
			cfg["listeners"].([]any)[0].(map[string]any)["port"] = port
		}
		writeRuntime(t, dir, cfg)
		reloadLocalCore(ctx, t, api)
		switch id {
		case "g1":
			probeHTTPProxy(t, addr, original, release, "unauthorized")
			probeHTTPProxy(t, addr, programProxyURL(c).User, release, "s2")
		case "g2", "g3":
			probeHTTPProxy(t, addr, programProxyURL(c).User, release, "")
		case "":
			if localPortReady(ctx, port) {
				t.Fatal("切换直连后仍在监听")
			}
		}
	}
}
