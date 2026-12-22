package dnsrelay

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const domainRulesSample = "exact.example\n+.all.Example\n.sub.example\n*.child.example\n"

func checkDomainRules(t *testing.T, match func(string) bool) {
	t.Helper()
	for name, want := range map[string]bool{
		"exact.example": true, "a.exact.example": false,
		"all.example": true, "A.B.All.Example.": true, "notall.example": false,
		"sub.example": false, "a.sub.example": true, "a.b.sub.example": true,
		"child.example": false, "one.child.example": true, "more.one.child.example": false,
		"example": false, "all.example.org": false,
	} {
		if match(name) != want {
			t.Errorf("match(%q) want %v", name, want)
		}
	}
}

func TestDomainRules(t *testing.T) {
	index, err := readDomains(strings.NewReader(domainRulesSample))
	if err != nil {
		t.Fatal(err)
	}
	checkDomainRules(t, index.matches)
	for _, bad := range []string{"", "+.a\n.\n", "x..net", "x/invalid", "invalid line", strings.Repeat("x", 1025)} {
		if _, err := readDomains(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted broken rules")
		}
	}
}

func TestDomainRulesProcess(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "mihomo")
	source := filepath.Join(dir, "domain cn.mrs")
	if err := os.WriteFile(source, []byte(domainRulesSample), 0600); err != nil {
		t.Fatal(err)
	}
	mock := `#!/bin/sh
test "$1 $2 $3" = "convert-ruleset domain mrs" || exit 1
test "$5" = "/dev/stdout" || test "$5" = "/proc/self/fd/1" || exit 1
cat "$4"
`
	for _, suffix := range []string{"", "exit 1", "printf 'bad rule\\n'"} {
		if err := os.WriteFile(bin, []byte(mock+suffix), 0700); err != nil {
			t.Fatal(err)
		}
		match, err := loadDomains(t.Context(), bin, source)
		if suffix == "" {
			if err != nil {
				t.Fatal(err)
			}
			checkDomainRules(t, match)
		} else if err == nil || match != nil {
			t.Fatal("published partial rule set")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := loadDomains(ctx, bin, source); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDomainRulesMihomo(t *testing.T) {
	bin := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if bin == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	src, mrs := filepath.Join(dir, "sample.txt"), filepath.Join(dir, "sample.mrs")
	if err := os.WriteFile(src, []byte(domainRulesSample), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, "convert-ruleset", "domain", "text", src, mrs)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write MRS: %v %s", err, out)
	}
	match, err := loadDomains(t.Context(), bin, mrs)
	if err != nil {
		t.Fatal(err)
	}
	checkDomainRules(t, match)
	t.Run("bundled", func(t *testing.T) {
		const bundled = "../rules/domain-cn.mrs"
		if _, err := os.Stat(bundled); os.IsNotExist(err) {
			t.Skip("独立测试机没有随包规则源文件")
		}
		cn, err := loadDomains(t.Context(), bin, bundled)
		if err != nil {
			t.Fatal(err)
		}
		if !cn("www.baidu.com") || !cn("example.cn") || cn("www.google.com") {
			t.Fatal("unexpected bundled rules")
		}
	})
}
