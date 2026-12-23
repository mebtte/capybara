package proxy

import (
	"context"
	"encoding/json"
	"fmt"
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
)

func runtimeTemplate(t *testing.T, c Config) coreMap {
	t.Helper()
	template, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	var config coreMap
	if err = json.Unmarshal(template, &config); err != nil {
		t.Fatal(err)
	}
	return config
}

func writeRuntime(t *testing.T, dir string, config coreMap) {
	t.Helper()
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "config.yaml"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func launchLocalCore(ctx context.Context, t *testing.T, binary, dir string, c Config, config coreMap) (controller, *http.Client) {
	t.Helper()
	writeRuntime(t, dir, config)
	if out, err := exec.CommandContext(ctx, binary, "-d", dir, "-t").CombinedOutput(); err != nil {
		t.Fatalf("Mihomo 校验失败: %v %s", err, out)
	}
	// 节点 DNS 测试使用独立的回环解析器, 其余测试沿用系统解析.
	if c.NodeDNS == nil || !c.NodeDNS.Enabled {
		delete(config, "dns")
	}
	delete(config, "tproxy-port")
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	api := controller{"http://" + addr, c.Secret, coreHTTP}
	// 用临时的回环 HTTP 入口送入真实请求, 仅为测试不同来源的 sub-rules 路由选择.
	inlet, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		l.Close()
		t.Fatal(err)
	}
	host := inlet.Addr().String()
	config["allow-lan"] = false
	config["port"] = inlet.Addr().(*net.TCPAddr).Port
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: host})}}
	config["external-controller"] = addr
	config["log-level"] = "warning"
	writeRuntime(t, dir, config)
	l.Close()
	inlet.Close()
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, binary, "-d", dir)
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); cmd.Wait() })
	deadline := time.Now().Add(8 * time.Second)
	// 控制器可能先于规则库就绪. 等待两份本地 MRS 完成加载后再触发测试请求.
	for {
		var rules coreRulesStatus
		if api.ready(ctx, c.Version) && api.call(ctx, http.MethodGet, "/providers/rules", &rules) &&
			rules.Providers["domain-cn"].RuleCount > 0 && rules.Providers["ip-cn"].RuleCount > 0 {
			return api, client
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			t.Fatal("内核版本或预置规则未就绪", rules)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func reloadLocalCore(ctx context.Context, t *testing.T, api controller) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, api.base+"/configs", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+api.secret)
	req.Header.Set("Content-Type", "application/json")
	response, err := coreHTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 204 {
		t.Fatal(response.StatusCode)
	}
}

// 用回环地址模拟节点接受健康探测, 拒绝转发到任何外部站点.
func fakeNode(t *testing.T, down *atomic.Bool) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() || r.Method != http.MethodConnect {
			w.WriteHeader(503)
			return
		}
		con, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer con.Close()
		con.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprint(con, "HTTP/1.1 200 Connection Established\r\n\r\n")
		if _, err := http.ReadRequest(buf.Reader); err == nil {
			fmt.Fprint(con, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
		}
	}))
	t.Cleanup(server.Close)
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
	return port
}

// 每个订阅的健康检查结果由内核合并一秒, 等待结果变化时重试一次.
func checkPriority(ctx context.Context, t *testing.T, api controller, c Config, want string) {
	t.Helper()
	var g struct{ Now string }
	end := time.Now().Add(4 * time.Second)
	for {
		for _, s := range c.Subscriptions {
			if err := api.act(ctx, c, "test", s.ID); err != nil {
				t.Fatal(err)
			}
		}
		if api.call(ctx, http.MethodGet, "/proxies/g1", &g) && g.Now == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("当前 %s, 期望 %s", g.Now, want)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
