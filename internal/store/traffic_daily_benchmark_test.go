package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 模拟 100 台设备每天都有流量. 两天由 nlbwmon 保存, SQLite 每轮滚动剩下的 88 天.
func BenchmarkTrafficDailyStorage(b *testing.B) {
	const days = 88
	path := filepath.Join(b.TempDir(), "data", "traffic.db")
	db, err := Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	size := func() int64 {
		info, err := os.Stat(path)
		if err != nil {
			b.Fatal(err)
		}
		return info.Size()
	}
	empty := size()
	rows := make(map[string]TrafficCounts, 100)
	for i := range 100 {
		rows[fmt.Sprintf("02:00:00:00:00:%02x", i)] = TrafficCounts{Upload: 1 << 20, Download: 1 << 30}
	}
	next := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	archive := func() {
		if err := db.ArchiveTrafficDay(b.Context(), next.Format(time.DateOnly), fmt.Sprintf("%064x", next.Unix()), rows); err != nil {
			b.Fatal(err)
		}
		next = next.AddDate(0, 0, 1)
	}
	for range days {
		archive()
	}
	full := size()
	for b.Loop() {
		for range days {
			if err := db.PruneTraffic(b.Context(), next.AddDate(0, 0, 1-days).Format(time.DateOnly), []string{}); err != nil {
				b.Fatal(err)
			}
			archive()
		}
	}
	b.ReportMetric(float64(empty), "B-empty")
	b.ReportMetric(float64(full-empty), "B-first")
	b.ReportMetric(float64(size()-empty), "B-rolling")
	var count int
	if err := db.db.QueryRow("SELECT count(*) FROM traffic_daily").Scan(&count); err != nil || count != days*len(rows) {
		b.Fatalf("daily rows: %d, %v", count, err)
	}
}

// 模拟东八区 100 台活跃设备, 先填满 90 个自然日, 再滚动一个完整窗口.
// 只量 SQLite 主文件. WAN 每小时原位更新同一基准和当日计数, 这里每天写一次最终值.
func BenchmarkTrafficCalendarStorage(b *testing.B) {
	const days, devices = 90, 100
	ctx := b.Context()
	path := filepath.Join(b.TempDir(), "data", "traffic.db")
	db, err := Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	size := func() int64 {
		info, err := os.Stat(path)
		if err != nil {
			b.Fatal(err)
		}
		return info.Size()
	}
	empty := size()
	rows := make(map[string]TrafficCounts, devices)
	for i := range devices {
		rows[fmt.Sprintf("02:00:00:00:00:%02x", i)] = TrafficCounts{Upload: 1 << 20, Download: 1 << 30}
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	next, previous := start, ""
	advance := func() {
		day := TrafficCalendarDay{At: next, Since: next, Complete: true, Rows: rows}
		if err := db.AdvanceTrafficCalendar(ctx, previous, day, func(map[string]TrafficReset) TrafficCalendarDay {
			return TrafficCalendarDay{Rows: rows, Complete: true}
		}); err != nil {
			b.Fatal(err)
		}
		date := next.Format(time.DateOnly)
		if err := db.UpdateWAN(ctx, next.AddDate(0, 0, 1-days).Format(time.DateOnly), func(h *WANHistory) bool {
			h.Base.Started, h.Base.Observed = start, next.Add(23*time.Hour)
			h.Base.BootID, h.Base.Device, h.Base.IfIndex = "edd10bea-baea-46f3-b87c-a980c05a410c", "eth1", 1
			counts := TrafficCounts{Upload: devices << 20, Download: devices << 30}
			h.Base.Upload += counts.Upload
			h.Base.Download += counts.Download
			h.Daily[date] = WANDay{TrafficCounts: counts}
			return true
		}); err != nil {
			b.Fatal(err)
		}
		// 03:15 仍处于前一天 08:00 开始的原始周期. 归档前保留最近两个原始周期.
		cycle := next.AddDate(0, 0, -1)
		if err := db.PruneTraffic(ctx, cycle.AddDate(0, 0, 1-days).Format(time.DateOnly), []string{}); err != nil {
			b.Fatal(err)
		}
		if archive := cycle.AddDate(0, 0, -2); !archive.Before(start) {
			if err := db.ArchiveTrafficDay(ctx, archive.Format(time.DateOnly), fmt.Sprintf("%064x", archive.Unix()), rows); err != nil {
				b.Fatal(err)
			}
		}
		next, previous = next.AddDate(0, 0, 1), date
	}
	for range days {
		advance()
	}
	full := size()
	for b.Loop() {
		for range days {
			advance()
		}
	}
	rolling := size()
	b.ReportMetric(float64(empty), "B-empty")
	b.ReportMetric(float64(full-empty), "B-first")
	b.ReportMetric(float64(rolling-empty), "B-rolling")
	b.ReportMetric(float64(rolling), "B-main")
	for table, want := range map[string]int{
		"traffic_calendar_days": days, "traffic_calendar_counts": days * devices,
		"wan_daily": days, "wan_baseline": 1, "traffic_archive_days": days - 2, "traffic_daily": 0,
	} {
		var count int
		if err := db.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != want {
			b.Fatalf("%s: %d rows, want %d, %v", table, count, want, err)
		}
	}
}
