package dnsrelay

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"testing"

	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

func TestDoHProviderIndex(t *testing.T) {
	for _, tc := range []struct {
		peer, dst string
		want      int
	}{
		{"127.0.0.1", "127.0.1.1", 0}, {"127.0.0.1", "127.0.1.8", 7},
		{"127.0.0.1", "127.0.1.9", -1}, {"192.168.1.2", "127.0.1.1", -1},
		{"127.0.0.1", "127.0.0.1", -1}, {"::1", "::1", -1},
	} {
		if i := providerIndex(netip.MustParseAddr(tc.peer), netip.MustParseAddr(tc.dst)); i != tc.want {
			t.Fatal(tc, i)
		}
	}
}

func TestDoHProviderReload(t *testing.T) {
	dir := t.TempDir()
	state := &dohRuntime{config: dir + "/config.json", active: dir + "/active", dir: dir}
	write := func(path string, data any) {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil || os.WriteFile(dir+"/new", raw, 0600) != nil || os.Rename(dir+"/new", path) != nil {
			t.Fatal(path)
		}
	}
	cfg := doh.Default()
	cfg.Enabled = true
	cfg.Providers[1].Target = "s0123456789abcdef"
	write(state.active, 1)
	write(state.config, cfg)
	write(dir+"/applied", 1)
	write(dir+"/dns.json", map[string]string{"secret": "test"})
	route := func(i int) dohRoute {
		t.Helper()
		config, _ := os.Stat(state.config)
		stamp, _ := os.Stat(dir + "/applied")
		return state.route(i, config, stamp)
	}
	first := route(1)
	if first.client == nil || route(1).client != first.client || route(0).client != nil {
		t.Fatal("代理配置与直连隔离失败")
	}
	check := func(want string) {
		t.Helper()
		endpoint, err := route(1).client.Proxy(&http.Request{})
		if err != nil || endpoint.String() != doh.ProxyURL("test", want).String() {
			t.Fatal("出口不符", err)
		}
	}
	check(cfg.Providers[1].Target)
	cfg.Providers[1].Target = "g0123456789abcdef"
	write(state.config, cfg)
	check(cfg.Providers[1].Target)
	second := route(1)
	write(dir+"/applied", 2)
	if second.client == first.client || second.client == route(1).client {
		t.Fatal("应重建旧连接池")
	}
	query := dnsQuery(t, "example.com", dnsmessage.TypeA)
	for _, enabled := range []bool{false, true} {
		cfg.Enabled = enabled
		if enabled {
			cfg.Providers[1].Target = "invalid"
		}
		write(state.config, cfg)
		var msg dnsmessage.Message
		if route(1).client != nil || msg.Unpack(state.query(t.Context(), netip.MustParseAddr("127.0.0.1"), 1, query)) != nil || msg.RCode != dnsmessage.RCodeServerFailure {
			t.Fatal("配置异常或停用后应关闭代理路径")
		}
	}
}
