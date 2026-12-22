package store

import (
	"path/filepath"
	"reflect"
	"testing"
)

func checkDeviceHistory(t *testing.T, db *Store, want ...DeviceHistory) {
	t.Helper()
	if got, err := db.DeviceHistory(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("history: %+v, %v, want %+v", got, err, want)
	}
}

func TestDeviceHistoryLatestSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	wifi := DeviceHistory{
		MAC: "02:11:22:33:44:55", Hostname: "desk", Addresses: []string{"192.168.1.9", "fd00::9"},
		Connection: "wifi", Interface: "phy0-ap0", SSID: "书房 WiFi", Band: "5g", LastSeen: 100,
	}
	wired := DeviceHistory{MAC: wifi.MAC, Connection: "wired", Interface: "lan2", LastSeen: 120}
	other := DeviceHistory{MAC: "02:11:22:33:44:56", Connection: "unknown", Addresses: []string{}, LastSeen: 105}
	t.Run("sample", func(t *testing.T) {
		db := openStore(t, path)
		if err := db.RecordDeviceHistory(t.Context(), []DeviceHistory{wifi, {MAC: other.MAC, LastSeen: other.LastSeen}}); err != nil {
			t.Fatal(err)
		}
		checkDeviceHistory(t, db, wifi, other)
		// 有线设备尚未取得新租约时沿用最近已知名称与地址. 迟到和重复的采样均应保持最新记录.
		duplicate := wifi
		duplicate.LastSeen = wired.LastSeen
		if err := db.RecordDeviceHistory(t.Context(), []DeviceHistory{wired, wifi, duplicate}); err != nil {
			t.Fatal(err)
		}
	})
	db := openStore(t, path)
	wired.Hostname, wired.Addresses = wifi.Hostname, wifi.Addresses
	checkDeviceHistory(t, db, wired, other)
	wired.Hostname, wired.Addresses, wired.LastSeen = "studio", []string{"192.168.2.7"}, 130
	if err := db.RecordDeviceHistory(t.Context(), []DeviceHistory{wired}); err != nil {
		t.Fatal(err)
	}
	checkDeviceHistory(t, db, wired, other)
}

func TestDeviceHistoryBatchRollback(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	first := DeviceHistory{MAC: "02:11:22:33:44:55", LastSeen: 10}
	const mac = "02:11:22:33:44:56"
	for _, invalid := range []DeviceHistory{
		{MAC: "ff:ff:ff:ff:ff:ff", LastSeen: 10},
		{MAC: mac, LastSeen: 0},
		{MAC: mac, LastSeen: 10, Addresses: []string{"192.168.1.2 192.168.1.3"}},
		{MAC: mac, LastSeen: 10, Connection: "other"},
	} {
		if err := db.RecordDeviceHistory(t.Context(), []DeviceHistory{first, invalid}); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
		checkDeviceHistory(t, db)
	}
}

func TestDeviceHistoryDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	db, other := openStore(t, path), openStore(t, path)
	ctx := t.Context()
	a := DeviceHistory{MAC: "02:11:22:33:44:55", Connection: "wired", LastSeen: 100, Addresses: []string{}}
	b := DeviceHistory{MAC: "02:11:22:33:44:56", Connection: "wifi", LastSeen: 100, Addresses: []string{}}
	totals := map[string]TrafficCounts{a.MAC: {Upload: 2}, b.MAC: {Download: 3}}
	if err := db.ArchiveTrafficDay(ctx, "2026-01-01", "sample", totals); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordDeviceHistory(ctx, []DeviceHistory{a, b}); err != nil {
		t.Fatal(err)
	}
	before := a.LastSeen
	a.LastSeen++
	if err := other.RecordDeviceHistory(ctx, []DeviceHistory{a}); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.DeleteDeviceRecord(ctx, a.MAC, before, ""); err != nil || ok {
		t.Fatalf("forgot reconnected device: %v, %v", ok, err)
	}
	if ok, err := db.DeleteDeviceRecord(ctx, b.MAC, b.LastSeen, ""); err != nil || !ok {
		t.Fatalf("forget unrelated device: %v, %v", ok, err)
	}
	checkDeviceHistory(t, db, a)
	if ok, err := db.DeleteDeviceRecord(ctx, a.MAC, a.LastSeen, ""); err != nil || !ok {
		t.Fatalf("forget after confirmation: %v, %v", ok, err)
	}
	checkDeviceHistory(t, db)
	if archive, err := db.TrafficArchive(ctx); err != nil || !reflect.DeepEqual(archive.Daily["2026-01-01"], totals) {
		t.Fatalf("traffic after deletion: %+v, %v", archive.Daily, err)
	}
}
