package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/dnsstats/model"
	"golang.org/x/net/dns/dnsmessage"
)

func statsQuestion(name string) dnsmessage.Question {
	return dnsmessage.Question{Name: dnsmessage.MustNewName(name + "."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
}

func snapshotOf(t *testing.T, s *Service) model.Snapshot {
	t.Helper()
	v, err := readStats(t.Context(), s.socket.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestLiveCounts(t *testing.T) {
	s, publish, _ := fixture(t)
	source := func(id string, rows ...dnsrules.Rule) dnsrules.Source {
		t.Helper()
		data, digest, err := dnsrules.EncodeFeed(rows)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.runDir+"/feed-"+digest, data, 0600); err != nil {
			t.Fatal(err)
		}
		return dnsrules.Source{ID: id, Name: "同名", Digest: digest, Count: len(rows)}
	}
	a := source("first", dnsrules.Rule{Name: "ads.example", Match: "suffix", Enabled: true, Action: "block"},
		dnsrules.Rule{Name: "pay.ads.example", Match: "exact", Enabled: true, Action: "allow"})
	b := source("second", dnsrules.Rule{Name: "b.example", Match: "exact", Enabled: true, Action: "block"})
	m := dnsrules.Manifest{Sources: []dnsrules.Source{a, b}, Rules: []dnsrules.Rule{
		{Name: "manual.example", Match: "subdomains", Enabled: true, Action: "block"},
		{Name: "nas.example", Match: "exact", Enabled: true, Action: "map", IPv4: "192.0.2.10"},
		{Name: "allow.example", Match: "exact", Enabled: true, Action: "allow"},
	}}
	data, _ := json.Marshal(m)
	publish(string(data))
	if err := s.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 32)
	if err := os.WriteFile(s.enhanced, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	first := snapshotOf(t, s)
	if first.Token != token || first.Since == 0 {
		t.Fatal(first)
	}
	path := s.socket.Addr().String()
	h := dnsmessage.Header{}
	ip4, ip6 := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")
	direct := func(name string) []byte { return s.Resolve(ip4, h, statsQuestion(name)) }
	proxy := func(name string, local bool) []byte {
		return Proxy(t.Context(), path, ip6, h, statsQuestion(name), local)
	}
	direct("Ads.example")
	proxy("ads.example", false)
	direct("pay.ads.example")
	proxy("b.example", false)
	proxy("sub.manual.example", false)
	if direct("nas.example") != nil || proxy("nas.example", true) != nil || proxy("ads.example", true) != nil {
		t.Fatal("本地域名由 dnsmasq 处理")
	}
	direct("allow.example")
	direct("ordinary.example")
	if r, err := lookup(t.Context(), path, "ads.example", false); err != nil || r.Action != "block" {
		t.Fatal("旧版代理协议", r, err)
	}
	// 诊断, 本机探测与读取统计均排除在查询次数之外.
	if _, err := lookup(t.Context(), path, "ads.example", true); err != nil {
		t.Fatal(err)
	}
	s.Resolve(netip.MustParseAddr("127.0.0.1"), h, statsQuestion("ads.example"))
	Proxy(t.Context(), path, netip.IPv6Loopback(), h, statsQuestion("ads.example"), false)
	if err := s.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	v := snapshotOf(t, s)
	var total model.Minute
	for _, m := range v.Minutes {
		total.Add(m)
	}
	if v.StartedAt != first.StartedAt || total.Queries != 11 || total.Blocked != 5 || total.Mapped != 2 || total.Allowed != 2 ||
		!maps.Equal(total.Sources, map[string]uint64{"first": 3, "second": 1, "manual": 1}) ||
		!maps.Equal(total.SubscriptionHits, map[string]uint64{"first": 4, "second": 1}) ||
		!maps.Equal(total.Hits, map[string]uint64{"subdomains:manual.example": 1, "exact:nas.example": 2, "exact:allow.example": 1}) {
		t.Fatal(v, total)
	}
	if len(v.Domains) != 3 || v.Domains[0] != (model.Ranking{Name: "ads.example", Count: 3}) ||
		len(v.Devices) != 2 || v.Devices[0] != (model.Ranking{Name: ip6.String(), Count: 3}) || v.Devices[1].Count != 1 {
		t.Fatal(v)
	}
	if err := os.WriteFile(s.enhanced, []byte("-"+token), 0600); err != nil {
		t.Fatal(err)
	}
	if v := snapshotOf(t, s); v.Token != "" || v.Since != 0 || len(v.Domains)+len(v.Devices) != 0 {
		t.Fatal(v)
	}
}

func TestStatsConcurrentReload(t *testing.T) {
	s, publish, _ := fixture(t)
	path := s.socket.Addr().String()
	q := statsQuestion("ads.example")
	ip := netip.MustParseAddr("192.0.2.10")
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 25 {
				s.Resolve(ip, dnsmessage.Header{}, q)
				Proxy(t.Context(), path, ip, dnsmessage.Header{}, q, false)
			}
		})
	}
	for range 10 {
		publish("{}")
		if err := s.refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		snapshotOf(t, s)
	}
	group.Wait()
	var total uint64
	for _, m := range snapshotOf(t, s).Minutes {
		total += m.Queries
	}
	if total != 200 {
		t.Fatal(total)
	}
}

func TestStatsTimeout(t *testing.T) {
	dir, err := os.MkdirTemp("", "s-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, Socket)
	if _, err := readStats(t.Context(), path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := readStats(ctx, path); err == nil || time.Since(start) > 500*time.Millisecond {
		t.Fatal(err)
	}
}

func TestEnhancedToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "enhanced")
	token := strings.Repeat("ab", 16)
	for _, value := range []string{token, token + "\n", strings.ToUpper(token), "-" + token, token[1:], strings.Repeat("x", 32), strings.Repeat("0", 4096)} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		want := ""
		if value == token {
			want = token
		}
		if enhancedToken(path) != want {
			t.Fatal("开关校验异常", len(value))
		}
	}
	if err := os.WriteFile(path, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path+"-link"); err != nil || enhancedToken(path+"-link") != "" {
		t.Fatal("符号链接", err)
	}
	if err := os.Chmod(path, 0644); err != nil || enhancedToken(path) != "" {
		t.Fatal("文件权限", err)
	}
}
