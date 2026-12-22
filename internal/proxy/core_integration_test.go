package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 指定已核对版本和来源的 CAPYBARA_TEST_MIHOMO 可用实际内核验证.
// 仅使用临时目录, 本机回环订阅, 模拟 HTTP 出站和随机控制端口.
func TestCoreMihomo(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	var phase atomic.Int32
	var down1, down2 atomic.Bool
	ports := map[string]string{"/s1": fakeNode(t, &down1), "/s2": fakeNode(t, &down2)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/target":
			w.WriteHeader(http.StatusAccepted)
		case "/probe":
			w.WriteHeader(204)
		case "/ip-cn", "/domain-cn":
			data, _ := initialRules.ReadFile("rules" + r.URL.Path + ".mrs")
			w.Write(data)
		case "/s1", "/s2":
			names := []string{"HK", "HK.*`(1)"}
			if phase.Load() == 1 {
				names = []string{"旧节点"}
			}
			if phase.Load() == 2 {
				names = nil
			}
			proxies := []coreMap{}
			port := ports[r.URL.Path]
			for _, name := range names {
				proxies = append(proxies, coreMap{"name": name, "type": "http", "server": "127.0.0.1", "port": port})
			}
			w.Header().Set("Subscription-Userinfo", "upload=12; download=34; total=99999; expire=2000000000")
			json.NewEncoder(w).Encode(coreMap{"proxies": proxies, "rules": []string{"MATCH,invalid"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	c := coreExample()
	c.Groups = append(c.Groups,
		Group{ID: "g4", Strategy: "fallback", Members: []Member{{Subscription: "s2", All: true}, {Subscription: "s1", Node: "HK"}}},
		Group{ID: "g5", Strategy: "url-test", Members: []Member{{Subscription: "s1", All: true}}},
	)
	for i, sub := range c.Subscriptions {
		c.Subscriptions[i].URL = server.URL + "/" + sub.ID
	}
	c.Rules.Direct = append(c.Rules.Direct, "127.0.0.1")
	config := runtimeTemplate(t, c)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	config["rules"] = []string{"SUB-RULE,(SRC-IP-CIDR,192.0.2.5/32),smart-g1", "SUB-RULE,(SRC-IP-CIDR,2001:db8::1/128),global-s1", "MATCH,REJECT"}
	for _, v := range config["proxy-providers"].(map[string]any) {
		v.(map[string]any)["health-check"].(map[string]any)["url"] = server.URL + "/probe"
	}
	for k, v := range config["rule-providers"].(map[string]any) {
		if strings.HasSuffix(k, "-cn") {
			v.(map[string]any)["url"] = server.URL + "/" + k
		}
	}
	// 首次启动仅含密钥和预置 MRS, 使用和生产相同的重载请求添加订阅.
	empty := runtimeTemplate(t, Config{Secret: c.Secret})
	api, client := launchLocalCore(ctx, t, binary, dir, c, empty)
	var rules coreRulesStatus
	if !api.call(ctx, http.MethodGet, "/providers/rules", &rules) || rules.Providers["domain-cn"].RuleCount <= 0 || rules.Providers["ip-cn"].RuleCount <= 0 {
		t.Fatal(rules)
	}
	delete(config, "dns")
	delete(config, "tproxy-port")
	config["external-controller"] = empty["external-controller"]
	config["allow-lan"] = false
	config["port"] = empty["port"]
	config["rules"].([]string)[0] = "SUB-RULE,(SRC-IP-CIDR,127.0.0.1/32),smart-g1"
	wantRoute := func(status int) {
		t.Helper()
		resp, err := client.Get(server.URL + "/target")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("出口返回 %d, 期望 %d", resp.StatusCode, status)
		}
	}
	writeRuntime(t, dir, config)
	reloadLocalCore(ctx, t, api)
	wantRoute(http.StatusAccepted)
	config["rules"].([]string)[0] = "SUB-RULE,(SRC-IP-CIDR,127.0.0.1/32),global-g1"
	writeRuntime(t, dir, config)
	reloadLocalCore(ctx, t, api)
	for _, action := range []string{"test", "refresh-rules"} {
		if err := api.act(ctx, c, action, "s2"); err != nil {
			t.Fatal(action, err)
		}
	}
	state := State{Subscriptions: slices.Clone(c.Subscriptions), Groups: slices.Clone(c.Groups)}
	api.read(ctx, c, &state)
	sub := state.Subscriptions[1]
	if !state.Service.Running || sub.Used != 46 || sub.Total != 99999 || len(sub.Nodes) != 2 || sub.Current == "" || state.Rules.Error != "" {
		t.Fatalf("状态错误: %+v", state)
	}
	expect := func(id string, want []string) {
		t.Helper()
		var group struct{ All []string }
		if !api.call(ctx, http.MethodGet, "/proxies/"+id, &group) || !slices.Equal(group.All, want) {
			t.Fatalf("分组 %s 实际 %v, 期望 %v", id, group.All, want)
		}
	}
	expect("g1", []string{"s2:HK.*`(1)", "s1:HK", "s2:HK"})
	expect("g2", []string{"DIRECT"})
	expect("g3", []string{"DIRECT"})
	expect("g4", []string{"s2:HK", "s2:HK.*`(1)", "s1:HK"})
	expect("g5", []string{"s1:HK", "s1:HK.*`(1)"})
	checkPriority(ctx, t, api, c, "s2:HK.*`(1)")
	wantRoute(http.StatusNoContent)
	down2.Store(true)
	checkPriority(ctx, t, api, c, "s1:HK")
	down1.Store(true)
	// 所有节点失效仍按第一顺位尝试, 空分组才直连.
	checkPriority(ctx, t, api, c, "s2:HK.*`(1)")
	down1.Store(false)
	checkPriority(ctx, t, api, c, "s1:HK")
	down2.Store(false)
	checkPriority(ctx, t, api, c, "s2:HK.*`(1)")
	for n := int32(1); n <= 2; n++ {
		phase.Store(n)
		for _, s := range c.Subscriptions {
			if err := api.act(ctx, c, "refresh", s.ID); (err == nil) != (n == 1) {
				t.Fatalf("更新阶段 %d, %v", n, err)
			}
		}
		expect("g1", []string{"DIRECT"})
		expect("g2", []string{"s1:旧节点"})
		// 只刷新订阅, 核对内核自动替换整订阅的节点, 更新失败时沿用上次结果.
		expect("g4", []string{"s2:旧节点"})
		expect("g5", []string{"s1:旧节点"})
		wantRoute(http.StatusAccepted)
	}
}
