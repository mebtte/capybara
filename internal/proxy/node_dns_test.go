package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"capybara/internal/doh"
	"capybara/internal/openwrt"
)

func TestNodeDNSPreferences(t *testing.T) {
	m := isolated(t)
	initial := snapshotState(t, m).NodeDNS
	if initial.Enabled || initial.Fallback || initial.Strategy != "ordered" || !openwrt.ValidRevision(initial.Revision) ||
		len(initial.Providers) != 2 || initial.Providers[0].Name != "阿里 DNS" || initial.Providers[1].Name != "腾讯 DNSPod" {
		t.Fatal(initial)
	}
	// 同期编辑订阅沿用旧配置格式, 节点 DNS 在首次保存时才写入配置文件.
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/nodes"})
	if c, data, err := m.load(); err != nil || c.NodeDNS != nil || bytes.Contains(data, []byte(`"nodeDNS"`)) {
		t.Fatal(c.NodeDNS, err)
	}
	first := Command{Action: "node-dns", Revision: initial.Revision, Strategy: "auto", Providers: initial.Providers[:1], Enabled: true}
	second := first
	second.Fallback = true
	submit(t, m, first)
	if m.Check(second) != ErrChanged || m.Execute(t.Context(), second, nil, nil) != ErrChanged {
		t.Fatal("过期的节点 DNS 设置应重新确认")
	}
	latest := snapshotState(t, m)
	if !latest.NodeDNS.Enabled || latest.NodeDNS.Fallback || latest.NodeDNS.Strategy != "auto" ||
		len(latest.Subscriptions) != 1 || latest.Service.Installed || latest.Service.Enabled {
		t.Fatal(latest)
	}
	second.Revision = latest.NodeDNS.Revision
	submit(t, m, second)
	after := snapshotState(t, m)
	if !after.NodeDNS.Fallback || after.NodeDNS.Revision == second.Revision || after.Service.Revision != latest.Service.Revision {
		t.Fatal(after)
	}
	if saved, data, err := m.load(); err != nil || saved.NodeDNS == nil || !reflect.DeepEqual(*saved.NodeDNS, second.NodeDNS()) ||
		bytes.Contains(data, []byte(`"revision"`)) {
		t.Fatal(saved.NodeDNS, err)
	}
}

func TestNodeDNSConfigurationValidation(t *testing.T) {
	c := Config{Secret: randomHex(32)}
	defaults := c.nodeDNSState()
	providers := doh.Default().Providers
	providers = append(providers, doh.Provider{Name: "自定义", URL: "https://dns.example/dns-query", Bootstrap: []string{"9.9.9.9"}})
	cmd := Command{Action: "node-dns", Revision: defaults.Revision, Strategy: "parallel", Providers: providers}
	for _, edit := range []func(*Command){
		func(q *Command) { q.Strategy = "unknown" },
		func(q *Command) { q.Providers = nil },
		func(q *Command) {
			q.Providers = append(q.Providers, doh.Provider{Name: "第九家", URL: "https://other.example/dns-query", Bootstrap: []string{"1.1.1.1"}})
		},
		func(q *Command) { q.Providers[0].Target = "g0123456789abcdef" },
		func(q *Command) { q.Providers[0].URL = "https://127.0.0.1/" },
		func(q *Command) { q.Providers[0].Bootstrap = []string{} },
		func(q *Command) { q.Providers[0].Name = q.Providers[1].Name },
	} {
		q := cmd
		q.Providers = append([]doh.Provider(nil), providers...)
		edit(&q)
		if err := c.edit(q); err != ErrInvalid || c.NodeDNS != nil {
			t.Fatal(q, err)
		}
		invalid := c
		dns := q.NodeDNS()
		invalid.NodeDNS = &dns
		data, _ := json.Marshal(invalid)
		if _, err := loadConfig(data); err != ErrConflict {
			t.Fatal(dns, err)
		}
	}
	if err := c.edit(cmd); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(c)
	if _, err := loadConfig(data); err != nil {
		t.Fatal(err)
	}
	c.NodeDNS.Revision = defaults.Revision
	data, _ = json.Marshal(c)
	if _, err := loadConfig(data); err != ErrConflict {
		t.Fatal("版本应由已保存的设置生成", err)
	}
	c.NodeDNS.Revision, c.NodeDNS.LastResult = "", "doh"
	data, _ = json.Marshal(c)
	if _, err := loadConfig(data); err != ErrConflict {
		t.Fatal("最近结果仅由转发器提供", err)
	}
}

func TestNodeDNSServiceAndRecovery(t *testing.T) {
	m := installedKernel(t, firstKernel)
	before := snapshotState(t, m)
	cmd := Command{Action: "node-dns", Revision: before.NodeDNS.Revision, Enabled: true, Strategy: "ordered", Providers: before.NodeDNS.Providers}
	submit(t, m, cmd)
	stopped := snapshotState(t, m)
	if stopped.Service.Enabled || !stopped.NodeDNS.Enabled || stopped.Service.Revision != before.Service.Revision {
		t.Fatal(stopped)
	}
	submit(t, m, Command{Action: "start", Revision: before.Service.Revision})
	cmd.Revision, cmd.Strategy = stopped.NodeDNS.Revision, "parallel"
	// 模拟服务重启和回滚连续中断. 重试时先恢复旧版本, 再检查请求版本.
	m.apply = func(context.Context, Config, bool) error { return errStartup }
	if err := m.Execute(t.Context(), cmd, nil, nil); err != errStartup || !m.Pending() {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); err != errStartup || !m.Pending() {
		t.Fatal(err)
	}
	m.apply = func(context.Context, Config, bool) error { return nil }
	stale := cmd
	stale.Revision = before.NodeDNS.Revision
	if err := m.Execute(t.Context(), stale, nil, nil); err != ErrChanged || m.Pending() {
		t.Fatal(err)
	}
	if c := assertKernel(t, m, firstKernel, "", true); !reflect.DeepEqual(c.nodeDNSState(), stopped.NodeDNS) {
		t.Fatal(c.NodeDNS)
	}
	submit(t, m, cmd)
	active := assertKernel(t, m, firstKernel, "", true)
	if !reflect.DeepEqual(*active.NodeDNS, cmd.NodeDNS()) {
		t.Fatal(active.NodeDNS)
	}
	cmd.Revision, cmd.Enabled = active.nodeDNSState().Revision, false
	submit(t, m, cmd)
	submit(t, m, Command{Action: "stop", Revision: active.serviceRevision()})
	if got := snapshotState(t, m).NodeDNS; got.Enabled || !reflect.DeepEqual(got.Providers, before.NodeDNS.Providers) {
		t.Fatal(got)
	}
}

func TestNodeDNSLastResult(t *testing.T) {
	path := t.TempDir() + "/node-dns.result"
	if result := readNodeDNSResult(path); result != "" {
		t.Fatal(result)
	}
	state := Config{}.nodeDNSState()
	for raw, want := range map[string]string{
		"doh": "doh", "wan": "wan", "failed": "failed", "": "", "doh\n": "", "WAN": "", "https://dns.example/": "",
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		state.LastResult = readNodeDNSResult(path)
		if state.LastResult != want {
			t.Fatalf("got %q want %q", state.LastResult, want)
		}
		data, _ := json.Marshal(state)
		if bytes.Contains(data, []byte(`"lastResult"`)) != (want != "") {
			t.Fatal(string(data))
		}
		if snapshot := (Config{NodeDNS: &state}).nodeDNSState(); snapshot.Revision != state.Revision || snapshot.LastResult != "" {
			t.Fatal(snapshot)
		}
	}
}

func TestNodeDNSReady(t *testing.T) {
	dir := t.TempDir()
	dns := NodeDNS{Enabled: true, Strategy: "ordered", Providers: doh.Default().Providers[:2]}
	publish := func(wan []string) {
		t.Helper()
		raw, err := json.Marshal(coreMap{"config": dns, "wan": wan})
		if err != nil || atomicWrite(dir+"/node-dns.json", raw, false) != nil {
			t.Fatal(err)
		}
	}
	if !nodeDNSReady(dir, nil) || nodeDNSReady(dir, &dns) {
		t.Fatal("初始化状态不符")
	}
	publish(nil)
	if nodeDNSReady(dir, &dns) {
		t.Fatal("转发器尚未监听")
	}
	if err := os.WriteFile(dir+"/dns.ready", []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	if !nodeDNSReady(dir, &dns) || nodeDNSReady(dir, nil) {
		t.Fatal("直连策略不符")
	}
	publish([]string{"192.0.2.1"})
	if nodeDNSReady(dir, &dns) {
		t.Fatal("关闭回退后应清理 WAN 地址")
	}
	dns.Fallback = true
	if nodeDNSReady(dir, &dns) {
		t.Fatal("运行策略与目标不符")
	}
	publish([]string{"192.0.2.1"})
	if !nodeDNSReady(dir, &dns) {
		t.Fatal("核对 WAN 策略失败")
	}
}
