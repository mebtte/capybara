package store

import (
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTrafficDailyMigration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "traffic.db")
	raw, err := OpenPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	const day = "2026-08-01"
	if _, err := raw.Exec(schema + `
		PRAGMA user_version=11;
		INSERT INTO traffic_archive_days VALUES('2026-08-01','original');
		INSERT INTO traffic_totals VALUES('02:11:22:33:44:55',x'000000000000000a',x'0000000000000032');
		INSERT INTO traffic_resets VALUES('02:11:22:33:44:55',1785542400,'2026-08-01',x'0000000000000002',zeroblob(8),0);`); err != nil {
		t.Fatal(err)
	}
	// 安装中断应同时撤销表结构和旧累计清理.
	trial, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := trial.Close(); err != nil {
		t.Fatal(err)
	}
	var old, daily int
	if err := raw.QueryRow(`SELECT count(*), (SELECT count(*) FROM sqlite_schema WHERE name='traffic_daily')
		FROM traffic_totals`).Scan(&old, &daily); err != nil || old != 1 || daily != 0 {
		t.Fatal(old, daily, err)
	}
	db := openStore(t, path)
	if err := raw.QueryRow("SELECT count(*) FROM traffic_totals").Scan(&old); err != nil || old != 0 {
		t.Fatal(old, err)
	}
	before, err := db.TrafficArchive(ctx)
	if err != nil || before.Days[day] != "original" || before.Daily[day] != nil {
		t.Fatal(before, err)
	}

	// 指纹匹配的原件可补录一次, 仍按原重置基准扣减.
	rows := map[string]TrafficCounts{archiveMAC: {Upload: 5, Download: 7}}
	if err := db.ArchiveTrafficDay(ctx, day, "other", rows); !errors.Is(err, ErrTrafficArchiveConflict) {
		t.Fatal(err)
	}
	if err := db.ArchiveTrafficDay(ctx, day, "original", map[string]TrafficCounts{"invalid": {Upload: 1}}); err == nil {
		t.Fatal("accepted corrupt rows")
	}
	if saved, complete, err := db.TrafficArchiveFingerprint(ctx, day); err != nil || complete || saved != "original" {
		t.Fatal(saved, complete, err)
	}
	for range 2 {
		if err := db.ArchiveTrafficDay(ctx, day, "original", rows); err != nil {
			t.Fatal(err)
		}
	}
	reopened := openStore(t, path)
	got, err := reopened.TrafficArchive(ctx)
	if err != nil || got.Version == before.Version || got.Daily[day][archiveMAC] != (TrafficCounts{Upload: 3, Download: 7}) {
		t.Fatal(got, err)
	}
}

func TestPruneTraffic(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "traffic.db")
	db := openStore(t, path)
	const oldest, previous, held = "2024-03-01", "2024-02-29", "2024-02-28"
	active := TrafficReset{At: 1709251200, Day: oldest}
	pending := TrafficReset{At: 1709164800, Day: previous, Pending: true}
	const thirdMAC = "02:11:22:33:44:77"
	for mac, reset := range map[string]TrafficReset{
		archiveMAC: {At: pending.At, Day: previous}, otherMAC: pending, thirdMAC: active,
	} {
		if err := db.SetTrafficReset(ctx, mac, reset); err != nil {
			t.Fatal(err)
		}
	}
	data := map[string]TrafficCounts{"02:11:22:33:44:88": {Upload: 100, Download: 23}}
	for _, day := range []string{oldest, previous, held} {
		if err := db.ArchiveTrafficDay(ctx, day, day, data); err != nil {
			t.Fatal(err)
		}
	}
	before, err := db.TrafficArchive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PruneTraffic(ctx, "2024-02-30", nil); !errors.Is(err, errTrafficArchive) {
		t.Fatal(err)
	}
	// 最后一步失败, 所有日期和指纹都应保留.
	if _, err := db.db.Exec(`CREATE TRIGGER interrupt BEFORE DELETE ON traffic_resets
		BEGIN SELECT RAISE(ABORT, 'test'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneTraffic(ctx, oldest, []string{held}); err == nil {
		t.Fatal("unexpected success")
	}
	if got, err := db.TrafficArchive(ctx); err != nil || !reflect.DeepEqual(got, before) {
		t.Fatal(got, err)
	}
	if _, err := db.db.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := db.PruneTraffic(ctx, oldest, []string{held}); err != nil {
			t.Fatal(err)
		}
		got, err := db.TrafficArchive(ctx)
		if err != nil || !maps.Equal(got.Days, map[string]string{held: held, oldest: oldest}) ||
			len(got.Daily) != 1 || !maps.Equal(got.Daily[oldest], data) {
			t.Fatal(got, err)
		}
		if resets, err := db.TrafficResets(ctx); err != nil || !maps.Equal(resets, map[string]TrafficReset{otherMAC: pending, thirdMAC: active}) {
			t.Fatal(resets, err)
		}
	}
	if err := db.PruneTraffic(ctx, oldest, []string{}); err != nil {
		t.Fatal(err)
	}
	single, err := db.TrafficArchive(ctx)
	if err != nil || len(single.Days) != 1 || single.Days[oldest] != oldest {
		t.Fatal(single, err)
	}
	// 新增一天并清理一天, 日期个数相同时也需让读取方察觉变化.
	const next = "2024-03-02"
	if err := db.ArchiveTrafficDay(ctx, next, "new", data); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneTraffic(ctx, next, []string{}); err != nil {
		t.Fatal(err)
	}
	if version, err := db.TrafficArchiveVersion(ctx); err != nil || version == single.Version {
		t.Fatal(version, err)
	}
}
