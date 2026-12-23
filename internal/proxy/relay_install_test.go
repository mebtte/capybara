package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgramUpdatePort(t *testing.T) {
	if !exists(caBundle) {
		t.Skip("需要路由器上的 CA 证书包")
	}
	ctx := t.Context()
	c := Config{Enabled: true, Version: recommended, Secret: randomHex(32),
		Subscriptions: []Subscription{{ID: "s0123456789abcdef", URL: "https://example.org/list"}}}
	m := New()
	ln, err := net.Listen("tcp4", "127.0.0.1:19056")
	if err != nil {
		t.Skip("更新端口正在使用", err)
	}
	defer ln.Close()
	if err := m.checkRelayChange(ctx, image{}, c); err != nil {
		t.Fatal("直连可独立启用", err)
	}
	c.ProgramUpdateTarget = c.Subscriptions[0].ID
	if err := m.checkRelayChange(ctx, image{}, c); err == nil || !strings.Contains(err.Error(), "19056") {
		t.Fatal("应提示端口冲突", err)
	}
	before, err := render(c)
	if err != nil {
		t.Fatal(err)
	}
	// 已启用的出口复用当前监听. 直连时允许该端口由其他服务继续使用.
	if err := m.checkRelayChange(ctx, before, c); err != nil {
		t.Fatal("热重载", err)
	}
	c.ProgramUpdateTarget = ""
	if err := m.checkRelayChange(ctx, before, c); err != nil {
		t.Fatal("恢复直连", err)
	}
}

// 使用升级前的设置和模板, 在写入脚本和程序后模拟启动失败及恢复中断.
func legacyProxy(t *testing.T) (*Manager, image) {
	t.Helper()
	if relayDigest() == "" {
		t.Skip("make dnsrelay 后验证内嵌程序迁移")
	}
	m := isolated(t)
	if err := directory(m.root); err != nil {
		t.Fatal(err)
	}
	pkg, _, binary := testKernelPackage(t)
	c := Config{Enabled: true, Version: firstKernel, Kernel: &pkg, Secret: randomHex(32),
		Subscriptions: []Subscription{{ID: "s0123456789abcdef", Name: "test", URL: "https://example.com/sub"}},
		Devices:       []Device{{MAC: "9a:d6:f8:68:58:a2", Mode: "global", Target: "s0123456789abcdef"}}}
	if err := os.WriteFile(m.versionPath(c.Version), binary, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := runtimeTemplate(t, c)
	delete(cfg, "x-dns-egress")
	delete(cfg, "listeners")
	delete(cfg["sub-rules"].(map[string]any), "dns-upstream")
	cfg["dns"] = coreMap{"listen": "[::]:19053", "enable": true, "enhanced-mode": "redir-host", "nameserver": []string{"127.0.0.1:53"}}
	template, _ := json.Marshal(cfg)
	c.Template = digestOf(template)
	settings, _ := json.Marshal(c)
	old := image{Settings: settings, Template: template}
	if err := m.activate(t.Context(), image{}, old, randomHex(32)); err != nil {
		t.Fatal(err)
	}
	return m, old
}

func TestRelayMigration(t *testing.T) {
	m, old := legacyProxy(t)
	relay := m.relayPath(relayDigest())
	calls := 0
	m.apply = func(_ context.Context, c Config, installed bool) error {
		calls++
		if !installed || !c.Enabled || len(c.Devices) != 1 || c.Devices[0].Target != "s0123456789abcdef" {
			t.Fatal("迁移时意外改变策略")
		}
		if calls == 1 {
			if c.Relay != relayDigest() || verifyRelay(relay, c.Relay) != nil {
				t.Fatal("缺少已验证的转发器")
			}
			return errStartup
		}
		if calls == 2 {
			return context.DeadlineExceeded
		}
		return nil
	}
	if err := m.Recover(t.Context()); !errors.Is(err, context.DeadlineExceeded) || !m.Pending() {
		t.Fatal(err)
	}
	if err := m.verifyFiles(old, old); err != nil {
		t.Fatal(err)
	}
	// 再次恢复原服务, 随后清理并重试迁移. 重复启动保持现状.
	for range 2 {
		if err := m.Recover(t.Context()); err != nil || m.Pending() {
			t.Fatal(err)
		}
	}
	c, _, err := m.load()
	if err != nil || c.Relay != relayDigest() || calls != 4 {
		t.Fatal(err, calls)
	}
	m.apply = func(context.Context, Config, bool) error { return nil }
	submit(t, m, Command{Action: "stop", Revision: c.serviceRevision()})
	if !exists(relay) {
		t.Fatal("停用应保留转发器")
	}
	submit(t, m, Command{Action: "uninstall", Revision: snapshotState(t, m).Service.Revision})
	if exists(relay) {
		t.Fatal("卸载残留转发器")
	}
}

func TestRelayMigrationConflict(t *testing.T) {
	m, old := legacyProxy(t)
	admin := []byte("admin")
	file := m.relayPath(relayDigest())
	if err := os.WriteFile(file, admin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); !errors.Is(err, ErrConflict) || m.Pending() {
		t.Fatal(err)
	}
	if err := m.verifyFiles(old, old); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); !bytes.Equal(got, admin) {
		t.Fatal("覆盖管理员文件")
	}
}

func TestRelayMigrationOnStart(t *testing.T) {
	m, _ := legacyProxy(t)
	path := m.relayPath(relayDigest())
	submit(t, m, Command{Action: "stop", Revision: snapshotState(t, m).Service.Revision})
	if err := m.Recover(t.Context()); err != nil || exists(path) {
		t.Fatal("停用期间应保留原版本", err)
	}
	s := snapshotState(t, m)
	if s.Service.Enabled {
		t.Fatal("恢复后意外启用代理")
	}
	submit(t, m, Command{Action: "start", Revision: s.Service.Revision})
	c, _, err := m.load()
	if err != nil || !c.Enabled || c.Relay != relayDigest() || verifyRelay(path, c.Relay) != nil {
		t.Fatal("重新启用时应安装转发器", err)
	}
}

func TestRelayUpgradeService(t *testing.T) {
	files := platformAssets()
	entry := files[len(files)-1]
	entry.path = filepath.Join(t.TempDir(), initScript)
	if err := os.MkdirAll(filepath.Dir(entry.path), 0700); err != nil {
		t.Fatal(err)
	}
	previous, err := os.ReadFile("testdata/service-meter")
	if err != nil || !entry.legacy(previous) {
		t.Fatal("旧服务入口未匹配", err)
	}
	a, b := bytes.Index(previous, []byte("    if [ -s ")), bytes.Index(previous, []byte("    procd_open_instance monitor"))
	if a < 0 || b < a {
		t.Fatal("服务未定义 DNS 进程")
	}
	// 旧版的服务入口先后增加了 DNS 转发进程和选中节点的内存目录.
	paths := []byte("    procd_set_param env SAFE_PATHS=" + runDir + "/picked\n")
	before := bytes.Replace(append(bytes.Clone(previous[:a]), previous[b:]...), paths, nil, 1)
	withDNS := bytes.Replace(previous, paths, nil, 1)
	if !entry.legacy(withDNS) {
		t.Fatal("升级前的 DNS 服务脚本摘要不匹配")
	}
	if err := os.WriteFile(entry.path, before, 0755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := entry.ensure(true); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := os.ReadFile(entry.path); !bytes.Equal(got, entry.content) {
		t.Fatal("旧脚本未升级")
	}
	if err := os.WriteFile(entry.path, append(before, '#'), 0755); err != nil {
		t.Fatal(err)
	}
	if err := entry.ensure(true); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
