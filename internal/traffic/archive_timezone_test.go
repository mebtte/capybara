package traffic

import (
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

func TestArchiveTimezoneAfterReset(t *testing.T) {
	const mb = 1_000_000
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "traffic.db")
	db := openArchive(t, path)
	h := &History{Resets: db}
	s := retentionFixture(0)
	s.rows[""][macA] = openwrt.Traffic{Download: 50 * mb}
	if _, err := h.Reset(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	s.rows[s.days[0]][macA] = openwrt.Traffic{Download: 55 * mb}
	s.rows[""][macA] = openwrt.Traffic{Download: mb}
	s.now = s.now.AddDate(0, 0, 30)
	if count, err := Compact(ctx, s, db, synced); err != nil || count != 1 || len(s.days) != 0 {
		t.Fatal(count, err, s.days)
	}
	if saved, err := db.TrafficArchive(ctx); err != nil || saved.Daily["2024-03-01"][macA].Download != 5*mb {
		t.Fatal(saved, err)
	}

	check := func(phase string, month uint64) {
		t.Helper()
		r, err := sampled(t, h, s.historySource, macA)
		if err != nil {
			t.Fatal(phase, err)
		}
		for i, want := range [5]uint64{1, 1, 1, month, 6} {
			if r.States[i] != ready || r.Totals[i] != (openwrt.Traffic{Download: want * mb}) {
				t.Errorf("%s period %d: %+v", phase, i, r)
			}
		}
	}

	// 同一 UTC 周期在西八区的本地归档日期早一天, 与重置日的日期差从 30 变为 29.
	east := s.now
	check("east", 1)
	s.now = east.In(time.FixedZone("west", -8*3600))
	check("west", 6)
	// 换时区后按原始文件日期归入近 30 天. SQLite 暂时不可用时保留当天读数.
	h.Invalidate()
	h.Resets = unavailableTotals{db}
	r, err := sampled(t, h, s.historySource, macA)
	if err != nil || r.States != [5]string{ready, incomplete, incomplete, incomplete, incomplete} || r.Totals[0].Download != mb {
		t.Fatal(r, err)
	}
	h.Stop()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	h = &History{Resets: openArchive(t, path)}
	defer h.Stop()
	check("reopened in west", 6)
	s.now = east
	check("back in east", 1)
}

func TestArchiveCacheAfterAnotherReset(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "stats.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := retentionFixture(30, 1)
	if n, err := Compact(ctx, s, db, synced); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if r, err := sampled(t, h, s.historySource, macA); err != nil || r.Totals[ninetyDays].Upload != 32 {
		t.Fatal(r, err)
	}

	// 校时回到前一周期后执行重置, 再回到之前缓存的周期. 昨天在重置后新增 4 字节.
	now := s.now
	s.now = now.AddDate(0, 0, -1)
	if pending, err := h.Reset(ctx, s, macA); err != nil || pending {
		t.Fatal(pending, err)
	}
	s.rows[s.days[0]][macA] = openwrt.Traffic{Upload: 5}
	s.now = now
	r, err := sampled(t, h, s.historySource, macA)
	if err != nil || r.States[ninetyDays] != ready || r.Totals[ninetyDays].Upload != 5 || r.Totals[1].Upload != 5 {
		t.Fatal(r, err)
	}
	if other, err := sampled(t, h, s.historySource, macB); err != nil || other.Totals[ninetyDays].Download != 200 {
		t.Fatal(other, err)
	}
}
