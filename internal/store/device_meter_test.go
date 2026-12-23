package store

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestDeviceMeterResetRollback(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db", "traffic.db")
	db := openStore(t, path)
	const mac = "02:12:34:56:78:9a"
	const day = "2026-12-23"
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	key := MeterKey{Day: day, MAC: mac}
	base := MeterKey{MAC: mac}
	initial := MeterCounts{Internet: TrafficCounts{Upload: math.MaxUint64 - 10}, LAN: TrafficCounts{Download: 123}, Legacy: TrafficCounts{Download: 64}}
	if err := db.UpdateDeviceMeter(ctx, day, "", TrafficReset{}, func(h *DeviceMeterHistory) bool {
		h.Started, h.Observed, h.Epoch = now, now, "a"
		h.Incomplete[day] = false
		h.Counts[key], h.Counts[base] = initial, initial
		return true
	}); err != nil {
		t.Fatal(err)
	}
	read := func() *DeviceMeterHistory {
		t.Helper()
		h, err := db.DeviceMeterHistory(ctx, day, mac)
		if err != nil {
			t.Fatal(err)
		}
		return &h
	}
	old := read()
	if old.Counts[key] != initial {
		t.Fatal("lost counter precision", old.Counts)
	}
	now = now.Add(time.Hour)
	reset := TrafficReset{At: now.Unix(), Day: day}
	resetOnce := func() error {
		return db.UpdateDeviceMeter(ctx, day, mac, reset, func(h *DeviceMeterHistory) bool {
			h.Observed = now
			h.Counts[base] = MeterCounts{Internet: TrafficCounts{Upload: math.MaxUint64}}
			return true
		})
	}
	// 在日值已清理, 新基准已写入, 整个事务即将发布时模拟故障.
	if _, err := db.db.Exec(`CREATE TRIGGER interrupt_meter BEFORE INSERT ON device_meter
        BEGIN SELECT RAISE(ABORT, 'interrupted'); END;`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := resetOnce(); err == nil {
			t.Fatal("reset should fail")
		}
		if got := read(); !reflect.DeepEqual(got, old) {
			t.Fatal("partial reset", got)
		}
	}
	if _, err := db.db.Exec("DROP TRIGGER interrupt_meter"); err != nil {
		t.Fatal(err)
	}
	if err := resetOnce(); err != nil {
		t.Fatal(err)
	}
	db = openStore(t, path)
	got := read()
	if _, ok := got.Counts[key]; ok || got.Resets[mac] != reset || !got.Observed.Equal(now) || got.Counts[base].Internet.Upload != math.MaxUint64 {
		t.Fatal("retry", got)
	}
}
