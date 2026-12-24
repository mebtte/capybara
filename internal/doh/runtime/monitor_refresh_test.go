package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/doh"
)

// 接口事件只刷新故障期间的 WAN 上游. 每次执行都从磁盘读取最近一轮探测结果.
func TestNativeMonitorRefresh(t *testing.T) {
	const config = `{"enabled":true,"generation":"one","fallback":true,"providers":[{}],"original":{"resolvfile":"wan"}}`
	const health = `{"generation":"one","state":"fallback","outage":true,"checkedAt":123,"changedAt":100,"results":[{"latencyMs":0,"reason":"timeout"}]}`
	script := `function command(line) {
    if (index(line, "ubus ") !== 0) exit(1);
    print("HUP");
    return 0;
}
` + strings.NewReplacer(
		"/var/run/capybara-doh/", "./", "/opt/capybara/doh/", "./",
		`/usr/bin/logger -p user.info -t \"capybara[$$]\"`, "cat >> log",
		"system(", "command(",
	).Replace(probe+upstream+monitor)
	if strings.Contains(script, "/usr/bin/logger") {
		t.Fatal("logger should run in isolation")
	}
	refresh := func(t *testing.T, dir, signal, servers string) string {
		t.Helper()
		out, err := nativeScript(t, dir, script, "refresh")
		if err != nil || string(out) != signal {
			t.Fatalf("refresh: %v, output %q, want %q", err, out, signal)
		}
		if data, err := os.ReadFile(filepath.Join(dir, "servers")); err != nil || string(data) != servers {
			t.Fatalf("servers %q, want %q: %v", data, servers, err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "health.json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	t.Run("WAN changes", func(t *testing.T) {
		dir := t.TempDir()
		fixture(t, dir, "active", "1")
		fixture(t, dir, "config.json", config)
		fixture(t, dir, "health.json", health)
		fixture(t, dir, "servers", "server=192.0.2.1\n")
		for _, step := range []struct{ wan, servers, state, signal string }{
			{"nameserver 192.0.2.2\n", "server=192.0.2.2\n", "fallback", "HUP"},
			{"nameserver 192.0.2.2\n", "server=192.0.2.2\n", "fallback", ""},
			{"", "\n", "failed", "HUP"},
			{"nameserver 192.0.2.3\n", "server=192.0.2.3\n", "fallback", "HUP"},
		} {
			fixture(t, dir, "wan", step.wan)
			raw := refresh(t, dir, step.signal, step.servers)
			var h struct {
				doh.Health
				Outage bool
			}
			if json.Unmarshal([]byte(raw), &h) != nil || h.State != step.state || h.Generation != "one" || !h.Outage ||
				h.CheckedAt != 123 || len(h.Results) != 1 || h.Results[0].Reason != "timeout" || h.Results[0].LatencyMs != 0 {
				t.Fatalf("WAN %q: %s", step.wan, raw)
			}
		}
	})
	for _, tc := range []struct{ name, cfg, status string }{
		{"running", config, strings.NewReplacer("fallback", "running", "true", "false").Replace(health)},
		{"old generation", config, strings.Replace(health, "one", "old", 1)},
		{"strict", strings.Replace(config, `"fallback":true`, `"fallback":false`, 1), health},
		{"disabled", strings.Replace(config, `"enabled":true`, `"enabled":false`, 1), health},
		{"stopped", config, health},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.name != "stopped" {
				fixture(t, dir, "active", "1")
			}
			fixture(t, dir, "config.json", tc.cfg)
			fixture(t, dir, "health.json", tc.status)
			fixture(t, dir, "wan", "nameserver 192.0.2.2\n")
			const current = "server=127.0.0.1#19553\n"
			fixture(t, dir, "servers", current)
			if got := refresh(t, dir, "", current); got != tc.status {
				t.Fatalf("unexpected health update: %s", got)
			}
		})
	}
}
