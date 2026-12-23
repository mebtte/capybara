package runtime

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/dnsstats/model"
)

func TestMinuteRetention(t *testing.T) {
	var s statistics
	start := time.Unix(1800000000, 123)
	block := dnsrules.Rule{Match: "exact", Name: "manual.example", Action: "block"}
	for i := range 10 {
		now := start.Add(time.Duration(i) * time.Minute)
		s.configure(now, "")
		for range i {
			s.record(now, netip.Addr{}, block.Name, block, dnsrules.ManualSource)
		}
	}
	now := start.Add(9 * time.Minute)
	snap := s.snapshot(now)
	if snap.StartedAt != start.UnixNano() || len(snap.Minutes) != 6 || snap.Token != "" || snap.Since != 0 || len(snap.Domains) != 0 || s.rankings.domains.byKey != nil {
		t.Fatal(snap)
	}
	for i, m := range snap.Minutes {
		n := uint64(i + 4)
		if !m.Rules || m.At != start.Unix()+int64(n)*60 || m.Blocked != n || m.Queries != n || m.Sources["manual"] != n || m.Hits["exact:manual.example"] != n {
			t.Fatal(m)
		}
	}
	snap.Minutes[5].Sources["manual"] = 0
	if s.snapshot(now).Minutes[5].Sources["manual"] != 9 {
		t.Fatal("重复读取应返回独立快照")
	}
	late := s.snapshot(now.Add(10 * time.Minute))
	if len(late.Minutes) != 1 || late.Minutes[0].Queries != 0 || !late.Minutes[0].Rules {
		t.Fatal(late)
	}
}

func TestRankingCaps(t *testing.T) {
	var s statistics
	now := time.Now()
	s.configure(now, strings.Repeat("a", 32))
	block := dnsrules.Rule{Action: "block"}
	hot := netip.MustParseAddr("192.0.2.1")
	for range 100 {
		s.record(now, hot, "hot.example", block, "first")
	}
	for i := range 3 * maxDomains {
		peer := netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)})
		s.record(now, peer, fmt.Sprintf("d%d.example", i), block, "first")
	}
	// 表满后仍能识别新出现的高频来源, 次数只来自其自身的查询.
	late := netip.MustParseAddr("2001:db8::100")
	for range 200 {
		s.record(now, late, "late.example", block, "first")
	}
	snap := s.snapshot(now)
	if len(s.rankings.domains.byKey) != maxDomains || len(s.rankings.devices.byKey) != maxDevices || len(snap.Domains) != topCount || len(snap.Devices) != topCount {
		t.Fatal("候选容量或展示限制异常")
	}
	for _, rows := range [][]model.Ranking{snap.Domains, snap.Devices} {
		if rows[0].Count != 200 || rows[1].Count != 100 || rows[2].Count != 1 {
			t.Fatal(rows)
		}
	}
	s.configure(now, strings.Repeat("b", 32))
	if s.rankings.domains.byKey != nil || s.rankings.devices.byKey != nil || len(s.snapshot(now).Domains) != 0 {
		t.Fatal("启用版本切换应清空排行")
	}
}

// 单独测量 DNS 热路径新增的内存聚合, 避免网络 I/O 和上游延迟影响结果.
func BenchmarkRecord(b *testing.B) {
	peer := netip.MustParseAddr("192.0.2.1")
	block := dnsrules.Rule{Match: "suffix", Name: "example", Action: "block"}
	for _, tc := range []struct {
		name, token, source string
		rule                dnsrules.Rule
	}{
		{"default", "", "", dnsrules.Rule{Action: "default"}},
		{"manual", "", dnsrules.ManualSource, block},
		{"feed", "", "abc", block},
		{"enhanced", strings.Repeat("a", 32), "abc", block},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var s statistics
			s.configure(time.Now(), tc.token)
			b.ReportAllocs()
			for b.Loop() {
				s.record(time.Now(), peer, "ads.example", tc.rule, tc.source)
			}
		})
	}
}
