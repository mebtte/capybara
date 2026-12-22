package traffic

import (
	"context"
	"errors"
	"maps"
	"math"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const idleMAC = "02:00:00:00:00:03"

func TestSevenDayTotalsBatch(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := retentionFixture(1, 2, 3, 6, 7)
	// 窗口首日已归档, 同日原件尚在. 昨天的文件名重复, 窗口外的文件损坏.
	s.days = append(s.days, s.days[0])
	s.err[s.days[4]] = errors.New("unreadable old file")
	if err := db.ArchiveTrafficDay(ctx, s.days[3], "saved", map[string]store.TrafficCounts{
		macA: {Upload: 9, Download: 6}, macB: {Download: 7},
	}); err != nil {
		t.Fatal(err)
	}
	const large = "02:00:00:00:00:04"
	s.rows[""][large] = openwrt.Traffic{Upload: math.MaxUint64, Download: 1}
	rows := []openwrt.Device{{MAC: macA, Online: true}, {MAC: macB}, {MAC: idleMAC}, {MAC: large}}
	got := h.SevenDayTotals(ctx, s, rows)
	if !maps.Equal(got, map[string]uint64{macA: 36, macB: 307, idleMAC: 0}) ||
		!maps.Equal(s.calls, map[string]int{"": 1, s.days[0]: 1, s.days[1]: 1, s.days[2]: 1}) {
		t.Fatal(got, s.calls)
	}
	for mac, value := range got {
		report, err := sampled(t, h, s.historySource, mac)
		if err != nil || report.States[2] != ready || report.Totals[2].Upload+report.Totals[2].Download != value {
			t.Fatal(mac, report, err)
		}
	}
}

func TestSevenDayTotalsResetReadOnly(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := retentionFixture(1, 2)
	start := cycleStart(s.now)
	today := start.Format(time.DateOnly)
	s.rows[""][macB] = openwrt.Traffic{Upload: 10, Download: 7}
	// 前天只有旧指纹. 只影响统计范围包含该日的设备.
	if err := db.ArchiveTrafficDay(ctx, s.days[1], "legacy", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneTraffic(ctx, today, []string{s.days[1]}); err != nil {
		t.Fatal(err)
	}
	const pending = "02:00:00:00:00:05"
	resets := map[string]store.TrafficReset{
		macA:    {At: start.Add(-time.Hour).Unix(), Day: s.days[0], Download: 1},
		macB:    {At: start.Unix(), Day: today, Upload: 8, Download: 8},
		pending: {At: start.Unix(), Day: today, Pending: true},
	}
	for mac, reset := range resets {
		if err := db.SetTrafficReset(ctx, mac, reset); err != nil {
			t.Fatal(err)
		}
	}
	rows := []openwrt.Device{{MAC: macA}, {MAC: macB}, {MAC: idleMAC}, {MAC: pending}}
	if got := h.SevenDayTotals(ctx, s, rows); !maps.Equal(got, map[string]uint64{macA: 5, macB: 2}) {
		t.Fatal(got)
	}
	s.err[s.days[0]] = errors.New("unreadable yesterday")
	if got := h.SevenDayTotals(ctx, s, rows); !maps.Equal(got, map[string]uint64{macB: 2}) {
		t.Fatal(got)
	}
	if got, err := db.TrafficResets(ctx); err != nil || !maps.Equal(got, resets) {
		t.Fatal(got, err)
	}
}

func TestSevenDayTotalsConcurrentChanges(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := &movedArchive{retentionSource: retentionFixture(2, 6)}
	rows := []openwrt.Device{{MAC: macA}, {MAC: macB}}
	s.move = func() error {
		_, err := Compact(ctx, s.retentionSource, db, synced)
		return err
	}
	if got := h.SevenDayTotals(ctx, s, rows); !maps.Equal(got, map[string]uint64{macA: 27, macB: 200}) || s.calls[""] != 1 {
		t.Fatal(got, s.calls)
	}
	// 与采样同时提交的重置只影响对应 MAC.
	source := &clockChangeSource{historySource: s.historySource, afterRead: func() {
		reset := store.TrafficReset{At: s.now.Unix(), Day: cycleStart(s.now).Format(time.DateOnly)}
		if err := db.SetTrafficReset(ctx, macA, reset); err != nil {
			t.Fatal(err)
		}
	}}
	if got := h.SevenDayTotals(ctx, source, rows); !maps.Equal(got, map[string]uint64{macB: 200}) {
		t.Fatal(got)
	}
}

func TestSevenDayTotalsRolloverAndFailure(t *testing.T) {
	h := new(History)
	defer h.Stop()
	rows := []openwrt.Device{{MAC: macA}}
	s := &clockChangeSource{historySource: fixture()}
	s.days = []string{"2024-03-01"}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 5}}
	s.afterRead = func() { s.now = s.now.Add(time.Second) }
	if got := h.SevenDayTotals(t.Context(), s, rows); got[macA] != 8 || s.calls[""] != 2 {
		t.Fatal(got, s.calls)
	}
	s.afterRead = func() { s.now = s.now.Add(24 * time.Hour) }
	if got := h.SevenDayTotals(t.Context(), s, rows); got != nil || s.calls[""] != 4 {
		t.Fatal(got, s.calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := h.SevenDayTotals(ctx, s, rows); got != nil || s.calls[""] != 4 {
		t.Fatal(got, s.calls)
	}
	s.daily = false
	if got := h.SevenDayTotals(t.Context(), s, rows); got != nil || s.calls[""] != 4 {
		t.Fatal(got, s.calls)
	}
}
