package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// 模拟 HTTP 节点在 CONNECT 隧道内直接提供两份 MRS. 所有响应均来自本地测试数据.
func ruleUpdateNode(t *testing.T, hits map[string]*atomic.Int32) int {
	t.Helper()
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusMethodNotAllowed)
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
		if err != nil {
			t.Error(err)
			return
		}
		defer req.Body.Close()
		if req.URL.Path == "/probe" {
			fmt.Fprint(conn, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
			return
		}
		count := hits[req.URL.Path]
		if count == nil {
			t.Errorf("意外的代理请求 %s", req.URL.Path)
			return
		}
		data, err := initialRules.ReadFile("rules" + req.URL.Path + ".mrs")
		if err != nil {
			t.Error(err)
			return
		}
		count.Add(1)
		fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(data))
		conn.Write(data)
	}))
	t.Cleanup(node.Close)
	return node.Listener.Addr().(*net.TCPAddr).Port
}

func TestCoreMihomoRuleUpdate(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	hits := map[string]*atomic.Int32{"/domain-cn": {}, "/ip-cn": {}}
	port := ruleUpdateNode(t, hits)
	var direct atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subscription":
			json.NewEncoder(w).Encode(coreMap{"proxies": []coreMap{{"name": "local", "type": "http", "server": "127.0.0.1", "port": port}}})
		case "/domain-cn", "/ip-cn":
			direct.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(origin.Close)
	sub := Subscription{ID: "s1", URL: origin.URL + "/subscription"}
	c := Config{Enabled: true, Version: recommended, Secret: "test-secret", Subscriptions: []Subscription{sub}}
	template := func() coreMap {
		cfg := runtimeTemplate(t, c)
		src := cfg["proxy-providers"].(map[string]any)["src-s1"].(map[string]any)
		src["health-check"].(map[string]any)["url"] = origin.URL + "/probe"
		for name, provider := range cfg["rule-providers"].(map[string]any) {
			provider.(map[string]any)["url"] = origin.URL + "/" + name
		}
		return cfg
	}
	ctx, cancel := context.WithTimeout(t.Context(), 16*time.Second)
	defer cancel()
	cfg := template()
	api, _ := launchLocalCore(ctx, t, binary, dir, c, cfg)
	if err := api.act(ctx, c, "refresh-rules", ""); err == nil || direct.Load() == 0 {
		t.Fatal("直连规则源应返回更新失败", err)
	}
	failed := direct.Load()

	// 从正式模板重新生成规则配置, 保留测试内核的随机控制端口.
	c.Rules.UpdateTarget = sub.ID
	cfg["rule-providers"] = template()["rule-providers"]
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	if err := api.act(ctx, c, "refresh-rules", ""); err != nil {
		t.Fatal("通过代理手动更新失败", err)
	}
	var manual coreRulesStatus
	if !api.call(ctx, http.MethodGet, "/providers/rules", &manual) {
		t.Fatal("读取规则状态失败")
	}
	for name := range cfg["rule-providers"].(map[string]any) {
		entry := manual.Providers[name]
		if hits["/"+name].Load() != 1 || entry.RuleCount <= 0 || entry.UpdatedAt.IsZero() {
			t.Fatalf("%s 手动更新异常: %+v", name, entry)
		}
	}
	// 改为分组并缩短周期, 再次重载后由独立内核触发下一次更新.
	c.Groups = []Group{{ID: "g1", Strategy: "fallback", Members: []Member{{Subscription: sub.ID, Node: "local"}}}}
	c.Rules.UpdateTarget = c.Groups[0].ID
	group := template()
	cfg["rule-providers"], cfg["proxy-groups"] = group["rule-providers"], group["proxy-groups"]
	for _, provider := range cfg["rule-providers"].(map[string]any) {
		provider.(map[string]any)["interval"] = 1
	}
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	for _, name := range []string{"domain-cn", "ip-cn"} {
		for {
			var status coreRulesStatus
			if api.call(ctx, http.MethodGet, "/providers/rules", &status) && hits["/"+name].Load() >= 2 &&
				status.Providers[name].UpdatedAt.After(manual.Providers[name].UpdatedAt) && status.Providers[name].RuleCount > 0 {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s 自动更新超时, 代理请求数 %d", name, hits["/"+name].Load())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	// 订阅移除成员后, 更新请求应失败并保留缓存.
	c.Groups[0].Members[0].Node = "removed"
	group = template()
	cfg["rule-providers"], cfg["proxy-groups"] = group["rule-providers"], group["proxy-groups"]
	writeRuntime(t, dir, cfg)
	reloadLocalCore(ctx, t, api)
	var cached coreRulesStatus
	if api.act(ctx, c, "refresh-rules", "") == nil || !api.call(ctx, http.MethodGet, "/providers/rules", &cached) ||
		cached.Providers["domain-cn"].RuleCount <= 0 || cached.Providers["ip-cn"].RuleCount <= 0 {
		t.Fatal("空分组未保留缓存", cached)
	}
	if direct.Load() != failed {
		t.Fatal("选择代理后仍有规则请求直连")
	}
}
