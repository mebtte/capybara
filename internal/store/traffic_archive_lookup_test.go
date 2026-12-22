package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficArchiveLookup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "traffic.db")
	reader, writer := openStore(t, path), openStore(t, path)
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	day := start.Format(time.DateOnly)
	check := func(want string, count int) {
		t.Helper()
		if got, daily, err := reader.TrafficArchiveFingerprint(ctx, day); err != nil || got != want || daily != (want != "") {
			t.Fatalf("fingerprint: %q, %v, %v", got, daily, err)
		}
		snapshot, err := reader.TrafficArchive(ctx)
		if err != nil || len(snapshot.Days) != count {
			t.Fatalf("snapshot: %+v, %v", snapshot, err)
		}
		if got, err := reader.TrafficArchiveVersion(ctx); err != nil || got != snapshot.Version {
			t.Fatalf("version: %q, %v", got, err)
		}
	}
	check("", 0)
	// 每日明细写入失败时, 另一个进程看到的指纹和计数都应保持原样.
	if err := writer.ArchiveTrafficDay(ctx, day, "first", map[string]TrafficCounts{"bad": {Upload: 1}}); err == nil {
		t.Fatal("accepted invalid MAC")
	}
	check("", 0)
	for range 2 {
		if err := writer.ArchiveTrafficDay(ctx, day, "first", nil); err != nil {
			t.Fatal(err)
		}
		check("first", 1)
	}
	next := start.AddDate(0, 0, 1)
	if err := writer.ArchiveTrafficDay(ctx, next.Format(time.DateOnly), "second", nil); err != nil {
		t.Fatal(err)
	}
	check("first", 2)
	if _, _, err := reader.TrafficArchiveFingerprint(ctx, "2026-09-31"); !errors.Is(err, errTrafficArchive) {
		t.Fatal("invalid day", err)
	}
	// 空指纹代表归档损坏, 清理和重复提交都应保留原件.
	if _, err := writer.db.Exec("PRAGMA ignore_check_constraints=1; UPDATE traffic_archive_days SET fingerprint=''"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reader.TrafficArchiveFingerprint(ctx, day); !errors.Is(err, errTrafficArchive) {
		t.Fatal("empty fingerprint", err)
	}
	if err := writer.ArchiveTrafficDay(ctx, day, "first", nil); !errors.Is(err, errTrafficArchive) {
		t.Fatal("damaged archive", err)
	}
}

func TestTrafficArchiveRange(t *testing.T) {
	ctx := t.Context()
	db := openStore(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	for _, day := range []string{"2024-02-27", "2024-02-28", "2024-02-29", "2024-03-01"} {
		if err := db.ArchiveTrafficDay(ctx, day, "file-"+day, map[string]TrafficCounts{archiveMAC: {Upload: 2}}); err != nil {
			t.Fatal(err)
		}
	}
	version, err := db.TrafficArchiveVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 设备列表仅查询前两天, 窗口外的旧记录损坏时仍能取得每日读数和归档版本.
	if _, err := db.db.Exec(`PRAGMA ignore_check_constraints=1;
		UPDATE traffic_daily SET upload=zeroblob(0) WHERE day='2024-02-27'`); err != nil {
		t.Fatal(err)
	}
	got, err := db.TrafficArchiveRange(ctx, "2024-02-28", "2024-03-01")
	if err != nil || got.Version != version || len(got.Days) != 2 || len(got.Daily) != 2 ||
		got.Daily["2024-02-28"][archiveMAC].Upload != 2 || got.Daily["2024-02-29"][archiveMAC].Upload != 2 {
		t.Fatal(got, err)
	}
}

func BenchmarkTrafficArchiveLookup(b *testing.B) {
	db, err := Open(filepath.Join(b.TempDir(), "data", "traffic.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	day := start.Format(time.DateOnly)
	rows := make(map[string]TrafficCounts, 1000)
	for i := range 1000 {
		rows[fmt.Sprintf("02:00:00:00:%02x:%02x", i>>8, i&255)] = TrafficCounts{Upload: 1}
	}
	if err := db.ArchiveTrafficDay(b.Context(), day, "file", rows); err != nil {
		b.Fatal(err)
	}
	b.Run("full", func(b *testing.B) {
		for b.Loop() {
			if _, err := db.TrafficArchive(b.Context()); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("fingerprint", func(b *testing.B) {
		for b.Loop() {
			if _, _, err := db.TrafficArchiveFingerprint(b.Context(), day); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("version", func(b *testing.B) {
		for b.Loop() {
			if _, err := db.TrafficArchiveVersion(b.Context()); err != nil {
				b.Fatal(err)
			}
		}
	})
}
