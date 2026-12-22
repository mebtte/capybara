package store

import (
	"errors"
	"maps"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const (
	archiveMAC = "02:11:22:33:44:55"
	otherMAC   = "02:11:22:33:44:66"
)

func TestTrafficArchiveResetAndPending(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "private", "archive.db"))
	ctx := t.Context()
	start := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC).In(time.FixedZone("UTC-5", -5*3600))
	reset := TrafficReset{At: start.Unix() + 200, Day: start.Format(time.DateOnly), Upload: 8, Download: 60}
	var sync int
	if err := db.db.QueryRow("PRAGMA synchronous").Scan(&sync); err != nil || sync < 2 {
		t.Fatalf("synchronous: %d, %v", sync, err)
	}
	if err := db.SetTrafficReset(ctx, archiveMAC, reset); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTrafficReset(ctx, otherMAC, TrafficReset{At: start.Unix(), Day: reset.Day, Pending: true}); err != nil {
		t.Fatal(err)
	}
	// 模拟跨时区归档, 日期使用本地文件名. 包含补读旧日期, 重置日单方向计数回退和次日计数.
	data := map[string]TrafficCounts{archiveMAC: {Upload: 10, Download: 50}, otherMAC: {Upload: 23, Download: 10}}
	for _, offset := range []int{1, -1, 0} {
		day := start.AddDate(0, 0, offset).Format(time.DateOnly)
		if err := db.ArchiveTrafficDay(ctx, day, "file-"+day, data); err != nil {
			t.Fatal(err)
		}
	}
	a, err := db.TrafficArchive(ctx)
	want := map[string]map[string]TrafficCounts{
		start.AddDate(0, 0, -1).Format(time.DateOnly): {},
		reset.Day: {archiveMAC: {Upload: 2}},
		start.AddDate(0, 0, 1).Format(time.DateOnly): {archiveMAC: data[archiveMAC]},
	}
	if err != nil || len(a.Days) != 3 || !reflect.DeepEqual(a.Daily, want) {
		t.Fatalf("unexpected archive: %+v, %v", a, err)
	}
}

func TestTrafficArchiveIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "archive.db")
	start := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	day := start.Format(time.DateOnly)
	data := map[string]TrafficCounts{
		archiveMAC: {Upload: 1 << 63, Download: math.MaxUint64},
		otherMAC:   {Upload: 8, Download: 9},
	}
	t.Run("concurrent", func(t *testing.T) {
		results := make(chan error, 2)
		for _, writer := range []*Store{openStore(t, path), openStore(t, path)} {
			go func() {
				results <- writer.ArchiveTrafficDay(t.Context(), day, "original", data)
			}()
		}
		for range 2 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
	})

	db := openStore(t, path)
	ctx := t.Context()
	if err := db.ArchiveTrafficDay(ctx, day, "changed", data); !errors.Is(err, ErrTrafficArchiveConflict) {
		t.Fatalf("replaced file: %v", err)
	}
	if err := db.ArchiveTrafficDay(ctx, day, "original", data); err != nil {
		t.Fatal(err)
	}
	if a, err := db.TrafficArchive(ctx); err != nil || !maps.Equal(a.Daily[day], data) ||
		!maps.Equal(a.Days, map[string]string{day: "original"}) {
		t.Fatalf("archive after reopening: %+v, %v", a, err)
	}

	next := start.AddDate(0, 0, 1)
	if err := db.SetTrafficReset(ctx, archiveMAC, TrafficReset{At: next.Unix(), Day: next.Format(time.DateOnly)}); err != nil {
		t.Fatal(err)
	}
	if err := db.ArchiveTrafficDay(ctx, day, "original", data); err != nil {
		t.Fatal(err)
	}
	// 同日已入库的文件和重置前尚未入库的文件均可能在重启后重新出现.
	before := start.AddDate(0, 0, -1)
	if err := db.ArchiveTrafficDay(ctx, before.Format(time.DateOnly), "earlier", data); err != nil {
		t.Fatal(err)
	}
	remaining := map[string]TrafficCounts{otherMAC: data[otherMAC]}
	if a, err := db.TrafficArchive(ctx); err != nil || len(a.Days) != 2 ||
		!maps.Equal(a.Daily[day], remaining) || !maps.Equal(a.Daily[before.Format(time.DateOnly)], remaining) {
		t.Fatalf("archive after reset: %+v, %v", a, err)
	}
}

func TestTrafficArchiveRollback(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "private", "archive.db"))
	ctx := t.Context()
	start := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	day := start.Format(time.DateOnly)
	data := map[string]TrafficCounts{archiveMAC: {Upload: math.MaxUint64, Download: math.MaxUint64}}
	if err := db.ArchiveTrafficDay(ctx, day, "file", data); err != nil {
		t.Fatal(err)
	}
	next := start.AddDate(0, 0, 1)
	// 相邻日期的计数可以分别达到 uint64 上限.
	if err := db.ArchiveTrafficDay(ctx, next.Format(time.DateOnly), "next", data); err != nil {
		t.Fatal(err)
	}
	// 在历史删除之后模拟重置基准写入失败. 检查两个操作共同回滚.
	if _, err := db.db.Exec(`CREATE TRIGGER fail_reset BEFORE INSERT ON traffic_resets
		BEGIN SELECT RAISE(ABORT, 'test'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTrafficReset(ctx, archiveMAC, TrafficReset{At: next.Unix(), Day: next.Format(time.DateOnly)}); err == nil {
		t.Fatal("reset succeeded despite SQL error")
	}
	if a, err := db.TrafficArchive(ctx); err != nil || !maps.Equal(a.Daily[day], data) ||
		!maps.Equal(a.Daily[next.Format(time.DateOnly)], data) ||
		!maps.Equal(a.Days, map[string]string{day: "file", next.Format(time.DateOnly): "next"}) {
		t.Fatalf("partial write: %+v, %v", a, err)
	}
}

func TestTrafficArchiveConcurrentReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "archive.db")
	worker, service := openStore(t, path), openStore(t, path)
	ctx := t.Context()
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	data := map[string]TrafficCounts{archiveMAC: {Upload: 8, Download: 9}, otherMAC: {Upload: 14, Download: 3}}
	// cron 和服务进程分别持有连接. 无论谁先提交, 重置设备的旧流量都应归零.
	results := make(chan error, 2)
	go func() {
		results <- worker.ArchiveTrafficDay(ctx, start.Format(time.DateOnly), "file", data)
	}()
	go func() {
		next := start.AddDate(0, 0, 1)
		results <- service.SetTrafficReset(ctx, archiveMAC, TrafficReset{At: next.Unix(), Day: next.Format(time.DateOnly)})
	}()
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if got, err := service.TrafficArchive(ctx); err != nil || len(got.Days) != 1 ||
		!maps.Equal(got.Daily[start.Format(time.DateOnly)], map[string]TrafficCounts{otherMAC: data[otherMAC]}) {
		t.Fatalf("archive during reset: %+v, %v", got, err)
	}
}

func TestTrafficArchiveResetDayAfterTimezoneChange(t *testing.T) {
	start := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		resetDay  string
		newOffset int
	}{
		{name: "west to east", resetDay: "2026-08-09", newOffset: 8},
		{name: "east to west", resetDay: "2026-08-10", newOffset: -5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := openStore(t, filepath.Join(t.TempDir(), "private", "archive.db"))
			reset := TrafficReset{At: start.Unix() + 900, Day: tc.resetDay, Upload: 2, Download: 10}
			if err := db.SetTrafficReset(ctx, archiveMAC, reset); err != nil {
				t.Fatal(err)
			}
			// 两个场景都归档 8 月 8 日到 11 日的文件, 在新时区推算周期起点.
			loc := time.FixedZone("new", tc.newOffset*3600)
			cycle := start.AddDate(0, 0, -2).In(loc)
			if tc.newOffset < 0 {
				cycle = cycle.AddDate(0, 0, 1)
			}
			rows := map[string]TrafficCounts{archiveMAC: {Upload: 10, Download: 30}}
			for range 4 {
				day := cycle.Format(time.DateOnly)
				if err := db.ArchiveTrafficDay(ctx, day, "file-"+day, rows); err != nil {
					t.Fatal(err)
				}
				cycle = cycle.AddDate(0, 0, 1)
			}
			got, err := db.TrafficArchive(ctx)
			if err != nil || len(got.Daily) != 4 {
				t.Fatalf("archive after timezone change: %+v, %v", got, err)
			}
			for day, daily := range got.Daily {
				want := rows[archiveMAC]
				if day < tc.resetDay {
					want = TrafficCounts{}
				} else if day == tc.resetDay {
					want = TrafficCounts{Upload: 8, Download: 20}
				}
				if daily[archiveMAC] != want {
					t.Fatalf("%s: %+v, want %+v", day, daily, want)
				}
			}
		})
	}
}
