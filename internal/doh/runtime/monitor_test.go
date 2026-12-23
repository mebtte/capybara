package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceSyntax(t *testing.T) {
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(service)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}

func nativeScript(t *testing.T, dir, script string, args ...string) ([]byte, error) {
	t.Helper()
	path, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	args = append([]string{"-"}, args...)
	if lib := os.Getenv("CAPYBARA_UCODE_LIB"); lib != "" {
		args = append([]string{"-L", lib}, args...)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(script)
	return cmd.CombinedOutput()
}

func fixture(t *testing.T, dir, path, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// 运行部署用 ucode, 把时钟等待、网络探测和系统命令替换为隔离输入.
func TestNativeMonitor(t *testing.T) {
	const encrypted = "server=127.0.0.1#19553\nserver=127.0.0.1#19554\n"
	const fallback = "server=192.0.2.1#53\nserver=192.0.2.2\nserver=2001:db8::1\n"
	for _, tc := range []struct {
		name, route, initial, next, noresolv string
		allow, interrupt                     bool
	}{
		{"fallback", "fallback", fallback, "server=192.0.2.1#53\nserver=192.0.2.3\n", "0", true, false},
		{"static", "fallback", "server=192.0.2.1#53\n", "server=192.0.2.1#53\n", "1", true, false},
		{"strict", "failed", "\n", "\n", "0", false, false},
		{"retry reload", "fallback", fallback, fallback, "0", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			config := fmt.Sprintf(`{"enabled":true,"generation":"one","fallback":%t,"providers":[{},{}],
				"original":{"server":["192.0.2.1#53"],"noresolv":"%s","resolvfile":"wan"}}`, tc.allow, tc.noresolv)
			fixture(t, dir, "config.json", config)
			fixture(t, dir, "wan", "nameserver 127.0.0.1\nnameserver 192.0.2.2\nnameserver 192.0.2.2\nnameserver ::1\nnameserver 2001:db8::1\n")
			script := fmt.Sprintf(`
let good = {reason:"", latencyMs:1}, bad = {reason:"timeout", latencyMs:0};
let miss = [bad, bad], a = [good, bad], b = [bad, good];
let rounds = [miss,miss,a,miss,miss,miss,miss,a,b,b], tick = 0, signals = 0;
function command(line) {
    if (index(line, "ubus ") === 0 && ++signals === 1 && %t) return 1;
    return 0;
}
`, tc.interrupt) + strings.NewReplacer(
				"/var/run/capybara-doh/", "./", "/opt/capybara-doh/", "./",
				"sleep(500);", "",
				`/usr/bin/logger -p user.info -t \"capybara[$$]\"`, "cat >> log",
				"system(", "command(", "results = probe(cfg.providers)", "results = rounds[tick++]",
				"sleep(max(1, start + period - nowMs()));", fmt.Sprintf(`
        print(sprintf("%%J\n", [readHealth(cfg.generation).state, fs.readfile("servers"), period, signals]));
        if (tick === 6 && %t) fs.writefile("wan", "nameserver 192.0.2.3\n");
        if (tick === length(rounds)) return;`, !tc.interrupt),
			).Replace(probe+upstream+monitor)
			if strings.Contains(script, "/usr/bin/logger") {
				t.Fatal("logger should run in isolation")
			}
			run := func(action string) string {
				t.Helper()
				out, err := nativeScript(t, dir, script, action)
				if err != nil {
					t.Fatalf("%s: %v: %s", action, err, out)
				}
				return string(out)
			}
			run("prepare")
			path := filepath.Join(dir, "servers")
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(run("watch")), "\n")
			if len(lines) != 10 {
				t.Fatal(lines)
			}
			for i, line := range lines {
				wantState, wantContent, period, signals := "running", encrypted, 30000, 0
				switch {
				case i < 5 && i != 2:
					period = 10000
				case i == 5:
					wantState, wantContent, signals = tc.route, tc.initial, 1
					if tc.interrupt {
						wantState = "failed"
					}
				case i >= 6:
					signals = 1
					if tc.next != tc.initial || tc.interrupt {
						signals++
					}
					if i < 9 {
						wantState, wantContent = tc.route, tc.next
					} else {
						signals++
					}
				}
				var row []any
				if json.Unmarshal([]byte(line), &row) != nil || len(row) != 4 ||
					row[0] != wantState || row[1] != wantContent || row[2] != float64(period) || row[3] != float64(signals) {
					t.Fatalf("round %d: %s", i+1, line)
				}
			}
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("serversfile inode changed: %v", err)
			}
			checkMonitorOutput(t, dir, tc.allow, tc.interrupt)
			run("clear")
			for _, name := range []string{"health.json", "active", "pending"} {
				if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Fatalf("%s remains: %v", name, err)
				}
			}
			fixture(t, dir, "config.json", `{"enabled":false,"providers":[{}]}`)
			if _, err := nativeScript(t, dir, script, "prepare"); err == nil {
				t.Fatal("disabled configuration accepted")
			}
		})
	}
}

func checkMonitorOutput(t *testing.T, dir string, allow, interrupt bool) {
	t.Helper()
	var health struct{ Generation, State string }
	data, err := os.ReadFile(filepath.Join(dir, "health.json"))
	if err != nil || json.Unmarshal(data, &health) != nil || health.Generation != "one" || health.State != "running" {
		t.Fatalf("unexpected health %q: %v", data, err)
	}
	var events []string
	data, err = os.ReadFile(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry struct{ Time, Level, Module, Action, Result string }
		if json.Unmarshal([]byte(line), &entry) != nil || entry.Module != "dns" || entry.Time == "" {
			t.Fatal(line)
		}
		events = append(events, entry.Level+" "+entry.Action+" "+entry.Result)
	}
	want := "INFO dns.upstream recovered"
	if allow {
		want = "WARN dns.fallback success," + want
	}
	if !allow || interrupt {
		want = "ERROR dns.upstream failed," + want
	}
	if strings.Join(events, ",") != want {
		t.Fatalf("events %v, want %q", events, want)
	}
}

// 直连和代理使用不同的回环入口. 列表重排后, 探测与 dnsmasq 保持相同顺序.
func TestNativeProviderRoutes(t *testing.T) {
	out, err := nativeScript(t, t.TempDir(), probe+upstream+`
let direct = {}, remote = {target: "s0123456789abcdef"};
for (let providers in [[direct,remote,direct],[remote,direct]]) {
    print(route({providers},false).content);
    for (let i = 0; i < length(providers); i++)
        print(join("#", endpoint(providers,i)) + "\n");
}`)
	const want = "server=127.0.0.1#19553\nserver=127.0.1.2#19053\nserver=127.0.0.1#19555\n" +
		"127.0.0.1#19553\n127.0.1.2#19053\n127.0.0.1#19555\n" +
		"server=127.0.1.1#19053\nserver=127.0.0.1#19554\n127.0.1.1#19053\n127.0.0.1#19554\n"
	if err != nil || string(out) != want {
		t.Fatalf("%s: %v", out, err)
	}
}
