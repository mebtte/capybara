package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 用不同时间的本地缓存模拟重启. 真实内核按每份订阅的实际间隔判断是否需要更新.
func TestCoreMihomoSubscriptionHours(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "providers"), 0700); err != nil {
		t.Fatal(err)
	}
	const nodes = `{"proxies":[{"name":"local","type":"http","server":"127.0.0.1","port":1}]}`
	updated := strings.Replace(nodes, `"local"`, `"new"`, 1)
	c := Config{Version: recommended, Enabled: true, Secret: "test-secret"}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	cases := []struct {
		id         string
		hours, age int
	}{
		{"s1", 1, 2}, {"s2", 12, 2}, {"s3", 12, 13}, {"s4", 24, 13}, {"s5", 24, 25}, {"s6", 0, 25},
	}
	hits := make([]atomic.Int32, len(cases))
	for i, tc := range cases {
		mux.HandleFunc("/"+tc.id, func(w http.ResponseWriter, r *http.Request) {
			hits[i].Add(1)
			w.Write([]byte(updated))
		})
		s := Subscription{ID: tc.id, URL: server.URL + "/" + tc.id, UpdateHours: tc.hours, AutoUpdate: tc.hours > 0}
		c.Subscriptions = append(c.Subscriptions, s)
		path := filepath.Join(dir, providerPath(s))
		stamp := time.Now().Add(-time.Duration(tc.age) * time.Hour)
		if err := os.WriteFile(path, []byte(nodes), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	// 两个整订阅共用分组, 按指定优先级分别使用手动更新的缓存和启动时自动刷新的节点.
	c.Groups = []Group{{ID: "g1", Strategy: "fallback", Members: []Member{
		{Subscription: "s6", All: true}, {Subscription: "s1", All: true},
	}}}
	cfg := runtimeTemplate(t, c)
	for _, provider := range cfg["proxy-providers"].(map[string]any) {
		provider.(map[string]any)["health-check"] = coreMap{"enable": false}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	api, _ := launchLocalCore(ctx, t, binary, dir, c, cfg)
	wantGroup := func(first string) {
		t.Helper()
		var group struct{ All []string }
		for {
			if api.call(ctx, http.MethodGet, "/proxies/g1", &group) && slices.Equal(group.All, []string{first, "s1:new"}) {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("整订阅分组刷新后顺序异常: %v", group.All)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	for hits[0].Load() == 0 || hits[2].Load() == 0 || hits[4].Load() == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("超过更新周期的订阅未刷新")
		case <-time.After(100 * time.Millisecond):
		}
	}
	for i, tc := range cases {
		if (hits[i].Load() > 0) != (tc.hours > 0 && tc.age > tc.hours) {
			t.Errorf("%s 周期 %d 小时, 缓存 %d 小时, 请求 %d 次", tc.id, tc.hours, tc.age, hits[i].Load())
		}
	}
	wantGroup("s6:local")
	if err := api.act(ctx, c, "refresh", "s6"); err != nil || hits[5].Load() != 1 {
		t.Fatal("手动更新失败", err)
	}
	wantGroup("s6:new")
	reloadLocalCore(ctx, t, api)
	wantGroup("s6:new")
}
