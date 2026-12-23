package dnsrules

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestFeedApply(t *testing.T) {
	dir := t.TempDir()
	m := Manifest{Rules: []Rule{{Name: "manual.example", Match: "exact", Action: "allow", Enabled: true}}}
	for _, item := range []struct{ name, action, text string }{
		{"allow", "allow", "pay.ads.example"},
		{"block", "block", "||example^\n||ads.example^\nmanual.example\npay.ads.example\n@@||test.ads.example^"},
		{"map", "map", "192.0.2.1 nas.example\n2001:db8::1 nas.example"},
	} {
		rows, _, err := parseFeed(t.Context(), strings.NewReader(item.text), "auto", item.action)
		if err != nil {
			t.Fatal(err)
		}
		data, digest, err := EncodeFeed(rows)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "feed-"+digest), data, 0600); err != nil {
			t.Fatal(err)
		}
		m.Sources = append(m.Sources, Source{Name: item.name, Digest: digest, Count: len(rows)})
	}
	rules, err := m.Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, action := range map[string]string{"manual.example": "allow", "ads.example": "block", "sub.ads.example": "block", "test.ads.example": "allow", "pay.ads.example": "allow", "sub.pay.ads.example": "block", "nas.example": "map", "other.example": "default"} {
		match, src := rules.Explain(name)
		if match.Action != action || action == "map" && (src != "map" || match.IPv4 != "192.0.2.1" || match.IPv6 != "2001:db8::1") {
			t.Fatal(name, match, src)
		}
	}
}

// 使用流式生成的无重复名单测量单次解析, 编码和加载.
func TestFeedScale(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("CAPYBARA_TEST_DNS_RECORDS"))
	if n == 0 {
		t.Skip("设置 CAPYBARA_TEST_DNS_RECORDS 指定测试条数")
	}
	if n < 1 || n > MaxRecords {
		t.Fatal(n)
	}
	dir := t.TempDir()
	f, err := os.CreateTemp(dir, "domains")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := bufio.NewWriter(f)
	for i := 0; i < n; i++ {
		fmt.Fprintf(out, "ad%06d.example\n", i)
	}
	if err := out.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	rules, _, err := parseFeed(t.Context(), f, "domains", "block")
	if err != nil || len(rules) != n {
		t.Fatal(len(rules), err)
	}
	measureFeed(t, rules)
}
func measureFeed(t *testing.T, rules []Rule) {
	n, dir, first := len(rules), t.TempDir(), strings.Clone(rules[0].Name)
	data, digest, err := EncodeFeed(rules)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "feed-"+digest), data, 0600); err != nil {
		t.Fatal(err)
	}
	report := func(stage string) {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		var usage unix.Rusage
		if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err != nil {
			t.Fatal(err)
		}
		peak := float64(usage.Maxrss)
		if runtime.GOOS == "linux" {
			peak *= 1024
		}
		t.Logf("%s 堆内存 %.1f MiB, 进程峰值 RSS %.1f MiB", stage, float64(m.HeapAlloc)/(1<<20), peak/(1<<20))
	}
	t.Logf("%d 条规则, 缓存 %.1f MiB", n, float64(len(data))/(1<<20))
	report("编码完成")
	runtime.KeepAlive(rules)
	runtime.KeepAlive(data)
	manifest := Manifest{Sources: []Source{{Name: "test", Digest: digest, Count: n}}}
	m, err := manifest.Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, source := m.Explain(first); source != "test" {
		t.Fatal("匹配失败")
	}
	report("加载完成")
	runtime.KeepAlive(m)
}
