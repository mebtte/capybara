package dnsrules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRulePrecedence(t *testing.T) {
	dir := t.TempDir()
	rows := []Rule{
		{Name: "example.com", Match: "suffix", Action: "block", Enabled: true},
		{Name: "pass.example.com", Match: "suffix", Action: "allow", Enabled: true},
		{Name: "ads.pass.example.com", Match: "exact", Action: "block", Enabled: true},
	}
	data, digest, err := EncodeFeed(rows)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "feed-"+digest)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{Rules: []Rule{
		{Name: "example.com", Match: "exact", Action: "allow", Enabled: true},
		{Name: "pass.example.com", Match: "subdomains", Action: "block", Enabled: true},
		{Name: "ok.pass.example.com", Match: "exact", Action: "map", IPv6: "fd00::1", Enabled: true},
		{Name: "safe.example.com", Match: "suffix", Action: "allow", Enabled: false},
	}, Sources: []Source{{Name: "test", Digest: digest, Count: len(rows)}}}
	m, err := manifest.Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"EXAMPLE.COM.": "allow", "z.example.com": "block", "notexample.com": "default",
		"pass.example.com": "allow", "x.pass.example.com": "block", "ok.pass.example.com": "map",
		"a.b.pass.example.com": "block", "safe.example.com": "block",
	} {
		r, source := m.Explain(name)
		if r.Action != want {
			t.Errorf("%s: got %+v %q", name, r, source)
		}
		if _, ok := m.Lookup(name); ok != (want == "map" || want == "block") {
			t.Error(name, ok)
		}
	}
	manifest.Rules = nil
	m, err = manifest.Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r, source := m.Explain("ads.pass.example.com"); r.Action != "allow" || source != "test" {
		t.Error(r, source)
	}
	if err := os.WriteFile(p, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Build(dir); err == nil {
		t.Fatal("accepted corrupt feed")
	}
}

func TestFeedOrder(t *testing.T) {
	dir := t.TempDir()
	store := func(name string, rows ...Rule) Source {
		t.Helper()
		data, digest, err := EncodeFeed(rows)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "feed-"+digest), data, 0600); err != nil {
			t.Fatal(err)
		}
		return Source{Name: name, Digest: digest, Count: len(rows)}
	}
	a := store("A",
		Rule{Name: "ads.test", Match: "suffix", Action: "block", Enabled: true},
		Rule{Name: "pay.ads.test", Match: "suffix", Action: "allow", Enabled: true},
		Rule{Name: "app.pay.ads.test", Match: "exact", Action: "block", Enabled: true},
		Rule{Name: "equal.test", Match: "exact", Action: "block", Enabled: true},
		Rule{Name: "both.test", Match: "suffix", Action: "block", Enabled: true},
	)
	b := store("B",
		Rule{Name: "www.ads.test", Match: "exact", Action: "allow", Enabled: true},
		Rule{Name: "equal.test", Match: "exact", Action: "allow", Enabled: true},
		Rule{Name: "both.test", Match: "exact", Action: "allow", Enabled: true},
		Rule{Name: "both.test", Match: "subdomains", Action: "allow", Enabled: true},
		Rule{Name: "app.pay.ads.test", Match: "exact", Action: "block", Enabled: true},
		Rule{Name: "local.test", Match: "exact", Action: "allow", Enabled: true},
	)
	c := store("C",
		Rule{Name: "equal.test", Match: "exact", Action: "map", IPv4: "192.0.2.1", Enabled: true},
		Rule{Name: "only.test", Match: "exact", Action: "map", IPv4: "192.0.2.2", Enabled: true},
	)
	for _, order := range [][]Source{{a, b, c}, {b, a, c}, {c, a, b}} {
		manifest := Manifest{
			Rules:   []Rule{{Name: "local.test", Match: "suffix", Action: "block", Enabled: true}},
			Sources: order,
		}
		m, err := manifest.Build(dir)
		if err != nil {
			t.Fatal(err)
		}
		check := func(name, source, action, match, ip string) {
			t.Helper()
			r, got := m.Explain(name)
			if got != source || r.Action != action || r.Match != match || r.IPv4 != ip {
				t.Errorf("first=%s %s: got %s %+v, want %s %s %s %s", order[0].Name, name, got, r, source, action, match, ip)
			}
		}
		check("local.test", "自定义规则", "block", "suffix", "")
		check("only.test", "C", "map", "exact", "192.0.2.2")
		// 先比较订阅顺序, 再处理同一订阅里的例外及域名范围.
		if order[0] == b {
			check("www.ads.test", "B", "allow", "exact", "")
			check("both.test", "B", "allow", "exact", "")
			check("sub.both.test", "B", "allow", "subdomains", "")
			check("app.pay.ads.test", "B", "block", "exact", "")
		} else {
			check("www.ads.test", "A", "block", "suffix", "")
			check("both.test", "A", "block", "suffix", "")
			check("sub.both.test", "A", "block", "suffix", "")
			check("app.pay.ads.test", "A", "allow", "suffix", "")
		}
		switch order[0] {
		case a:
			check("equal.test", "A", "block", "exact", "")
		case b:
			check("equal.test", "B", "allow", "exact", "")
		case c:
			check("equal.test", "C", "map", "exact", "192.0.2.1")
		}
	}
}

func TestNormalizeRules(t *testing.T) {
	v := Rule{Name: "NAS.HOME.", Match: "exact", Action: "map", IPv4: "192.168.0.2", IPv6: "fd00:0::1", Enabled: true}
	r, err := Normalize(v)
	if err != nil || r.Name != "nas.home" || r.IPv6 != "fd00::1" {
		t.Fatal(r, err)
	}
	for _, rows := range [][]Rule{nil, {v, r}, {{Name: "x", Action: "map", Match: "exact"}}, {{Name: "*.test", Match: "suffix", Action: "block"}}, {{Name: "x", Match: "exact", Action: "allow", IPv4: "1.1.1.1"}}, {{Name: "x", Match: "subdomains", Action: "map", IPv6: "::ffff:192.168.1.1"}}} {
		if _, err := NormalizeRules(rows); err == nil {
			t.Fatal(rows)
		}
	}
}
