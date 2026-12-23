package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/doh"
)

func TestNativeMonitorRecentChecks(t *testing.T) {
	source, _, ok := strings.Cut(monitor, "run(ARGV[0]);")
	if !ok {
		t.Fatal("missing monitor entry point")
	}
	dir := t.TempDir()
	script := probe + upstream + strings.ReplaceAll(source, "/var/run/capybara-doh/", "./")
	out, err := nativeScript(t, dir, script+`
let results = [{reason:"", latencyMs:15}, {reason:"timeout", latencyMs:0}, {reason:"", latencyMs:12}];
for (let i = 0; i < 20; i++)
    record("one", "running", results, readHealth("one"), false);
let last = readHealth("one");
record("one", "running", results, last, false, last.checkedAt);
print(sprintf("%J", readHealth("one")));`)
	var h struct {
		Serial int
		Recent []struct {
			Check                bool
			Successes, LatencyMS int
		}
	}
	if err != nil || json.Unmarshal(out, &h) != nil || h.Serial != 21 || len(h.Recent) != 16 {
		t.Fatalf("recent checks %s: %v", out, err)
	}
	for i, round := range h.Recent {
		if i == 15 {
			if round.Check || round.Successes != 0 || round.LatencyMS != 0 {
				t.Fatal("refresh", round)
			}
		} else if !round.Check || round.Successes != 2 || round.LatencyMS != 27 {
			t.Fatal(i, round)
		}
	}
}

// 直接调用部署脚本的文件写入逻辑. 旧版把权限值当成了 384 和 420 字节的写入上限.
func TestNativeMonitorLargeFiles(t *testing.T) {
	source, _, ok := strings.Cut(monitor, "run(ARGV[0]);")
	if !ok {
		t.Fatal("missing monitor entry point")
	}
	script := probe + upstream + strings.ReplaceAll(source, "/var/run/capybara-doh/", "./")
	for _, count := range []int{7, 8} {
		t.Run(fmt.Sprintf("%d providers", count), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "health.json")
			// 覆盖早期版本在写入中断后残留的宽权限临时文件.
			fixture(t, dir, "health.json.new", "partial")
			if err := os.Chmod(path+".new", 0644); err != nil {
				t.Fatal(err)
			}
			results := make([]doh.Result, count)
			for i := range results {
				if i < 3 {
					results[i].LatencyMs = 100 + i
				} else {
					results[i].Reason = "timeout"
				}
			}
			raw, err := json.Marshal(results)
			if err != nil {
				t.Fatal(err)
			}
			generation := strings.Repeat("a", 32)
			out, err := nativeScript(t, dir, script+`record(ARGV[0], "running", json(ARGV[1]), null, false);`, generation, string(raw))
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			data, err := os.ReadFile(path)
			var h doh.Health
			if err != nil || json.Unmarshal(data, &h) != nil || h.Generation != generation || h.State != "running" || !reflect.DeepEqual(h.Results, results) {
				t.Fatalf("health %q: %v", data, err)
			}
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("health permissions: %v, %v", info, err)
			}
		})
	}
	t.Run("long WAN fallback", func(t *testing.T) {
		dir := t.TempDir()
		var wan, want strings.Builder
		for i := 1; i <= 32; i++ {
			fmt.Fprintf(&wan, "nameserver 192.0.2.%d\n", i)
			fmt.Fprintf(&want, "server=192.0.2.%d\n", i)
		}
		fixture(t, dir, "wan", wan.String())
		out, err := nativeScript(t, dir, script+`
let fallback = route({fallback:true, original:{resolvfile:"wan"}}, true);
if (!publish(fallback.content)) exit(1);`)
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if data, err := os.ReadFile(filepath.Join(dir, "servers")); err != nil || string(data) != want.String() {
			t.Fatalf("fallback %q: %v", data, err)
		}
	})
}
