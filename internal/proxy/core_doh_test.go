package proxy

import (
	"cmp"
	"context"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"capybara/internal/doh"
)

func TestCoreSystemDoH(t *testing.T) {
	c := coreExample()
	c.Relay = cmp.Or(relayDigest(), strings.Repeat("1", 64))
	c.Devices = []Device{{Mode: "smart", Target: "g1"}}
	c.ProgramUpdateTarget = "s1"
	cfg := runtimeTemplate(t, c)
	listeners := cfg["listeners"].([]any)
	if len(listeners) != 4 {
		t.Fatal("应同时保留设备隧道和程序更新入口")
	}
	l := listeners[2].(map[string]any)
	if l["name"] != dohListener || l["rule"] != dohListener || l["type"] != "http" ||
		l["listen"] != "127.0.0.1" || l["port"] != float64(doh.ProxyPort) {
		t.Fatal("系统 DoH 监听配置错误")
	}
	users := l["users"].([]any)
	rules := cfg["sub-rules"].(map[string]any)[dohListener].([]any)
	if len(users) != 5 || len(rules) != 6 || rules[5] != "MATCH,REJECT" {
		t.Fatal("订阅或分组缺少认证或拒绝规则")
	}
	for i, id := range []string{"s1", "s2", "g1", "g2", "g3"} {
		user := users[i].(map[string]any)
		password, _ := doh.ProxyURL(c.Secret, id).User.Password()
		target := id
		if id[0] == 'g' {
			target = "dns-" + id
		}
		if user["username"] != id || user["password"] != password || rules[i] != "IN-USER,"+id+","+target {
			t.Fatal("出口凭据或路由错误", id)
		}
	}
	groups := map[string]bool{}
	for _, entry := range cfg["proxy-groups"].([]any) {
		g := entry.(map[string]any)
		name := g["name"].(string)
		if groups[name] {
			t.Fatal("重复创建分组", name)
		}
		groups[name] = true
		if (name == "dns-g1" || name == "dns-g2") && g["empty-fallback"] != "REJECT" {
			t.Fatal("空分组应拒绝代理查询", name)
		}
	}
	if relayDigest() != "" && !slices.Contains(servicePorts(c), doh.ProxyPort) {
		t.Fatal("应检查系统 DoH 监听端口")
	}
	c.Relay = strings.Repeat("2", 64)
	if slices.Contains(servicePorts(c), doh.ProxyPort) || !dohListenerReady(t.Context(), c) {
		t.Fatal("升级回滚应允许旧版模板")
	}
	c.ProgramUpdateTarget, c.Devices, c.Enabled = "", nil, false
	if runtimeTemplate(t, c)["listeners"] != nil {
		t.Fatal("停用代理时应释放入口")
	}
	c.Enabled, c.Subscriptions, c.Groups = true, nil, nil
	if runtimeTemplate(t, c)["listeners"] != nil {
		t.Fatal("无出口时应释放入口")
	}
}

func TestSystemDoHPort(t *testing.T) {
	c := coreExample()
	legacy, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	c.Relay = strings.Repeat("1", 64)
	current, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", doh.ProxyURL(c.Secret, "s1").Host)
	if err != nil {
		t.Skip("系统 DoH 端口已占用", err)
	}
	defer l.Close()
	c.Relay = strings.Repeat("2", 64)
	if err := checkDoHPort(t.Context(), legacy, c); err == nil || !strings.Contains(err.Error(), "19057") {
		t.Fatal("旧模板升级时应提示端口冲突", err)
	}
	if err := checkDoHPort(t.Context(), current, c); err != nil {
		t.Fatal("热重载应复用原端口", err)
	}
	c.Enabled = false
	if err := checkDoHPort(t.Context(), legacy, c); err != nil {
		t.Fatal("端口占用时仍可停用", err)
	}
}

func TestCoreMihomoSystemDoH(t *testing.T) {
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
	c.Groups[0].Members = []Member{{Subscription: "s2", Node: "HK"}}
	cfg, addr, port := localHTTPProxy(t, c)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dns := cfg["dns"]
	api, _ := launchLocalCore(ctx, t, binary, dir, c, cfg)
	// 恢复生产配置中的内部 DNS, 验证按认证用户名选择出口时保留原始域名.
	cfg["dns"] = dns
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	// 由回环节点回显完整服务商域名和自定义端口, 同一入口按凭据区分出口.
	const resolver = "resolver.invalid:8443"
	user := func(id string) *url.Userinfo { return doh.ProxyURL(c.Secret, id).User }
	probeHTTPProxy(t, addr, nil, resolver, "unauthorized")
	probeHTTPProxy(t, addr, doh.ProxyURL("wrong", "s1").User, resolver, "unauthorized")
	probeHTTPProxy(t, addr, user("s1"), resolver, "s1")
	probeHTTPProxy(t, addr, user("g1"), resolver, "s2")
	for _, id := range []string{"g2", "g3"} {
		probeHTTPProxy(t, addr, user(id), resolver, "")
	}
	c.Groups[0].Members = []Member{{Subscription: "s1", All: true}}
	c.Groups = c.Groups[:1]
	next := runtimeTemplate(t, c)
	for _, key := range []string{"sub-rules", "proxy-groups", "listeners"} {
		cfg[key] = next[key]
	}
	cfg["listeners"].([]any)[0].(map[string]any)["port"] = port
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	probeHTTPProxy(t, addr, user("g1"), resolver, "s1")
	probeHTTPProxy(t, addr, user("g2"), resolver, "unauthorized")
}
