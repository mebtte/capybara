package runtime

import (
	"fmt"
	"net/netip"
	"testing"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/dnsstats/model"
)

func TestMinuteRetention(t *testing.T) {
	var s statistics
	start := time.Unix(1800000000, 123)
	block := dnsrules.Rule{Match: "exact", Name: "manual.example", Action: "block"}
	s.current(start)
	for i := range 10 {
		now := start.Add(time.Duration(i) * time.Minute)
		for range i {
			s.record(now, netip.Addr{}, block.Name, block, dnsrules.ManualSource)
		}
	}
	now := start.Add(9 * time.Minute)
	snap := s.snapshot(now)
	if snap.StartedAt != start.UnixNano() || len(snap.Minutes) != 6 {
		t.Fatal(snap)
	}
	for i, m := range snap.Minutes {
		n := uint64(i + 4)
		if !m.Rules || m.At != start.Unix()+int64(n)*60 || m.Blocked != n || m.Queries != n || m.Sources["manual"] != n || m.Hits["exact:manual.example"] != n ||
			m.Domains[block.Name] != n || len(m.Devices) != 0 {
			t.Fatal(m)
		}
	}
	snap.Minutes[5].Sources["manual"] = 0
	snap.Minutes[5].Domains[block.Name] = 0
	if newest := s.snapshot(now).Minutes[5]; newest.Sources["manual"] != 9 || newest.Domains[block.Name] != 9 {
		t.Fatal("重复读取应返回独立快照")
	}
	late := s.snapshot(now.Add(10 * time.Minute))
	if len(late.Minutes) != 1 || late.Minutes[0].Queries != 0 || !late.Minutes[0].Rules || len(late.Minutes[0].Domains) != 0 {
		t.Fatal(late)
	}
}

func TestRankingCaps(t *testing.T) {
	var s statistics
	now := time.Unix(1800000000, 0)
	block := dnsrules.Rule{Action: "block"}
	hot := netip.MustParseAddr("192.0.2.1")
	s.record(now, hot, "hot.example", block, "first")
	for i := range model.MinuteDomainLimit * 2 {
		peer := netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)})
		s.record(now, peer, fmt.Sprintf("d%d.example", i), block, "first")
	}
	before := s.snapshot(now).Minutes[0]
	// 分钟桶满后继续累计已有条目, 新来源在下一个分钟桶重新参加排行.
	late := netip.MustParseAddr("2001:db8::100")
	s.record(now, late, "late.example", block, "first")
	s.record(now, hot, "hot.example", block, "first")
	current := s.snapshot(now).Minutes[0]
	if len(current.Domains) != model.MinuteDomainLimit || len(current.Devices) != model.MinuteDeviceLimit || current.Blocked != before.Blocked+2 ||
		current.Domains["late.example"] != 0 || current.Devices[late.String()] != 0 ||
		before.Domains["hot.example"] != 1 || before.Devices[hot.String()] != 1 || current.Domains["hot.example"] != 2 || current.Devices[hot.String()] != 2 {
		t.Fatal("当前快照应继续累计原有条目, 保留之前的独立快照和所有拦截总数")
	}
	next := now.Add(time.Minute)
	s.record(next, late, "late.example", block, "first")
	if snap := s.snapshot(next); len(snap.Minutes) != 2 ||
		snap.Minutes[1].Domains["late.example"] != 1 || snap.Minutes[1].Devices[late.String()] != 1 {
		t.Fatal("新分钟应从空的候选池开始累计", snap)
	}
}

// 单独测量 DNS 热路径新增的内存聚合, 避免网络 I/O 和上游延迟影响结果.
func BenchmarkRecord(b *testing.B) {
	peer := netip.MustParseAddr("192.0.2.1")
	block := dnsrules.Rule{Match: "suffix", Name: "example", Action: "block"}
	for _, tc := range []struct {
		name, source string
		rule         dnsrules.Rule
	}{
		{"default", "", dnsrules.Rule{Action: "default"}},
		{"manual", dnsrules.ManualSource, block},
		{"feed", "abc", block},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var s statistics
			b.ReportAllocs()
			for b.Loop() {
				s.record(time.Now(), peer, "ads.example", tc.rule, tc.source)
			}
		})
	}
}
