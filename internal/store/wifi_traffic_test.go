package store

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestWiFiTrafficAtomic(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openStore(t, path)
	at := time.Date(2026, 12, 22, 23, 59, 0, 123, time.UTC)
	next := at.Add(time.Minute)
	counts := TrafficCounts{Upload: math.MaxUint64, Download: 1 << 63}
	first := WANBaseline{Observed: at, BootID: "edd10bea-baea-46f3-b87c-a980c05a410c",
		Device: "phy0-ap0", IfIndex: 4, TrafficCounts: counts}
	second := first
	second.Device, second.IfIndex, second.Observed = "phy1-ap0", 5, next
	want := map[string]*WiFiHistory{
		"home": {
			Started: at, Observed: next,
			Bands: map[string]WANBaseline{"radio0": first, "radio1": second},
			Daily: map[string]WANDay{"2026-12-22": {TrafficCounts: counts}, "2026-12-23": {}},
		},
		"guest": {
			Started: at, Observed: at,
			Bands: map[string]WANBaseline{"radio0": first},
			Daily: map[string]WANDay{"2026-12-22": {Incomplete: true}},
		},
	}
	if err := db.UpdateWiFiTraffic(ctx, "2026-12-22", func(all map[string]*WiFiHistory) bool {
		all["home"], all["guest"] = want["home"], want["guest"]
		return true
	}); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		got, err := db.WiFiHistory(ctx)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("WiFi history: %+v, %v, want %+v", got, err, want)
		}
	}
	db = openStore(t, path)
	check()
	change := func(all map[string]*WiFiHistory) bool {
		h := all["home"]
		delete(h.Bands, "radio1")
		b := h.Bands["radio0"]
		b.Upload, b.Observed = 10, next.Add(time.Hour)
		h.Bands["radio0"], h.Observed = b, b.Observed
		h.Daily["2026-12-23"] = WANDay{TrafficCounts: counts, Incomplete: true}
		return true
	}
	if err := db.UpdateWiFiTraffic(ctx, "2026-12-23", func(all map[string]*WiFiHistory) bool {
		change(all)
		return false
	}); err != nil {
		t.Fatal(err)
	}
	check()

	// 在过期清理和基准更新完成后中断, 重新打开数据库应保留整组旧读数.
	if _, err := db.db.ExecContext(ctx, `CREATE TRIGGER fail_wifi BEFORE INSERT ON wifi_traffic_daily
		BEGIN SELECT RAISE(ABORT,'interrupted'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateWiFiTraffic(ctx, "2026-12-23", change); err == nil {
		t.Fatal("expected interrupted WiFi traffic update")
	}
	db = openStore(t, path)
	check()
	if _, err := db.db.ExecContext(ctx, "DROP TRIGGER fail_wifi"); err != nil {
		t.Fatal(err)
	}
	change(want)
	delete(want, "guest")
	delete(want["home"].Daily, "2026-12-22")
	for range 2 {
		if err := db.UpdateWiFiTraffic(ctx, "2026-12-23", change); err != nil {
			t.Fatal(err)
		}
		check()
	}
}

func TestWiFiTrafficConcurrentSamples(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	left, right := openStore(t, path), openStore(t, path)
	at := time.Date(2026, 12, 23, 0, 30, 0, 0, time.FixedZone("", 8*3600))
	const date = "2026-12-23"
	sample := func(all map[string]*WiFiHistory) bool {
		if all["ap"] == nil {
			all["ap"] = &WiFiHistory{Started: at, Observed: at, Daily: make(map[string]WANDay)}
		}
		day := all["ap"].Daily[date]
		day.Upload++
		all["ap"].Daily[date] = day
		return true
	}
	done := make(chan error, 2)
	for _, db := range []*Store{left, right} {
		go func() { done <- db.UpdateWiFiTraffic(ctx, date, sample) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	got, err := left.WiFiHistory(ctx)
	if err != nil || got["ap"] == nil || got["ap"].Daily[date].Upload != 2 ||
		got["ap"].Started.Format(time.RFC3339) != at.Format(time.RFC3339) {
		t.Fatal(got, err)
	}
}
