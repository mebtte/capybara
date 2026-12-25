package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStatusHistoryRetainsRatesAndRollingWindow(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
	db := openStore(t, path)
	start := time.Unix(1_800_000_000, 0)
	record := func(at time.Time, boot string, n uint64, device string) {
		t.Helper()
		point := StatusPoint{Temperatures: map[string]float64{"soc": 0}}
		counter := StatusCounters{Time: at.Unix(), Boot: boot,
			CPU: &StatusTick{Busy: 20 * n, Idle: 80 * n},
			WAN: &StatusLink{Device: device, Index: 2, Uptime: 120 + n*60, Download: n * 1024 * 60}}
		if err := RecordStatusSample(ctx, path, counter, point); err != nil {
			t.Fatal(err)
		}
	}
	record(start, "boot-a", 1, "eth0")
	record(start.Add(time.Minute), "boot-a", 2, "eth0")
	record(start.Add(time.Minute+3*time.Second), "boot-a", 10, "eth0")
	record(start.Add(2*time.Minute), "boot-a", 3, "eth1")
	record(start.Add(3*time.Minute), "boot-b", 1, "eth1")
	read := func(now time.Time, after int64, size int) []StatusPoint {
		t.Helper()
		rows, err := db.StatusHistory(ctx, now, after)
		if err != nil || len(rows) != size {
			t.Fatalf("points = %+v, error = %v", rows, err)
		}
		return rows
	}
	points := read(start.Add(3*time.Minute), 0, 4)
	if points[0].CPU != nil || points[1].CPU == nil || *points[1].CPU != 20 ||
		points[1].Download == nil || *points[1].Download != 1024 ||
		points[1].Upload == nil || *points[1].Upload != 0 ||
		points[2].Download != nil || points[3].CPU != nil {
		t.Fatalf("unexpected readings: %+v", points)
	}
	if value, exists := points[1].Temperatures["soc"]; !exists || value != 0 {
		t.Fatal("zero temperature lost")
	}
	read(start.Add(3*time.Minute), points[1].Time, 2)
	day := start.Add(24*time.Hour + time.Minute)
	record(day, "boot-b", 30, "eth1")
	read(day, 0, 3)
	var count int
	if err := db.db.QueryRowContext(ctx, "SELECT count(*) FROM status_history").Scan(&count); err != nil || count != 3 {
		t.Fatal("old rows were not pruned", count, err)
	}
}
