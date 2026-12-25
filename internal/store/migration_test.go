package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func checkMigrationVersion(t *testing.T, q queryer, want int) {
	t.Helper()
	var version int
	if err := q.QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil || version != want {
		t.Fatalf("version: %d, %v, want %d", version, err, want)
	}
}

func TestNewDatabaseTables(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	const want = "device_aliases,device_cleanups,device_history,device_meter,device_meter_counts,device_meter_days,dns_history,power_cycles,proxy_traffic_baseline,proxy_traffic_counts,proxy_traffic_days,proxy_traffic_forgotten,proxy_traffic_subscriptions,sessions,settings,status_history,traffic_archive_days,traffic_calendar_counts,traffic_calendar_days,traffic_daily,traffic_resets,traffic_totals,wan_baseline,wan_daily,wifi_traffic,wifi_traffic_bands,wifi_traffic_daily"
	var tables string
	if err := db.db.QueryRowContext(t.Context(), `SELECT group_concat(name ORDER BY name)
		FROM sqlite_schema WHERE type='table' AND name NOT GLOB 'sqlite_*'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != want {
		t.Fatalf("application tables: %s, want %s", tables, want)
	}
}

func TestReopenVersion10(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	raw, err := OpenPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	// 版本 10 的额外数据随原库保留, 供回滚后继续使用.
	if _, err := raw.Exec(schema + `
		CREATE TABLE device_notes (mac TEXT PRIMARY KEY, note TEXT NOT NULL) STRICT, WITHOUT ROWID;
		INSERT INTO device_notes VALUES('02:11:22:33:44:55','书房');
		UPDATE settings SET port=9100;
		PRAGMA user_version=10;`); err != nil {
		t.Fatal(err)
	}
	db := openStore(t, path)
	if port, err := db.Port(t.Context()); err != nil || port != 9100 {
		t.Fatalf("existing port: %d, %v", port, err)
	}
	checkMigrationVersion(t, db.db, 10)
	if got, err := db.WiFiHistory(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("initial WiFi history: %v, %v", got, err)
	}
	if _, err := db.DeviceHistory(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DeviceCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	if aliases, err := db.DeviceAliases(t.Context()); err != nil || len(aliases) != 0 {
		t.Fatalf("initial aliases: %v, %v", aliases, err)
	}
	var note string
	if err := raw.QueryRow("SELECT note FROM device_notes WHERE mac='02:11:22:33:44:55'").Scan(&note); err != nil || note != "书房" {
		t.Fatalf("legacy data: %q, %v", note, err)
	}
}

func TestDeviceHistoryMigrationRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	raw, err := OpenPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(schema + "UPDATE settings SET port=9100; PRAGMA user_version=11;"); err != nil {
		t.Fatal(err)
	}
	trial, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer trial.Close()
	if _, err := trial.tx.Exec("SELECT last_seen FROM device_history UNION ALL SELECT last_seen FROM device_cleanups UNION ALL SELECT alias FROM device_aliases"); err != nil {
		t.Fatal(err)
	}
	if err := trial.Close(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := raw.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name IN ('device_history','device_cleanups','device_aliases')").Scan(&count); err != nil || count != 0 {
		t.Fatalf("device tables after rollback: %d, %v", count, err)
	}
	db := openStore(t, path)
	checkMigrationVersion(t, db.db, 11)
	if got, err := db.WiFiHistory(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("initial WiFi history: %v, %v", got, err)
	}
	if got, err := db.Port(t.Context()); err != nil || got != 9100 {
		t.Fatalf("port: %d, %v", got, err)
	}
	if rows, err := db.DeviceHistory(t.Context()); err != nil || len(rows) != 0 {
		t.Fatalf("history: %v, %v", rows, err)
	}
}

func TestInitializationAbortAndRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	m, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	checkMigrationVersion(t, m.tx, schemaVersion)
	if port, err := m.Port(); err != nil || port != DefaultPort {
		t.Fatalf("port during trial: %d, %v", port, err)
	}
	// 监听或防火墙检查失败时, 关闭事务应同时撤销表、索引和版本号.
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	checkMigrationVersion(t, raw, 0)
	var count int
	if err := raw.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("objects after cancellation: %d, %v", count, err)
	}
	db := openStore(t, path)
	checkMigrationVersion(t, db.db, schemaVersion)
	if err := db.SetPort(t.Context(), 9100); err != nil {
		t.Fatal(err)
	}
	// 再次准备时只读取已提交的设置. 中断的事务保持原值.
	next, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if port, err := next.Port(); err != nil || port != 9100 {
		t.Fatalf("prepared port: %d, %v", port, err)
	}
	if _, err := next.tx.Exec("UPDATE settings SET port=9000"); err != nil {
		t.Fatal(err)
	}
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
	if port, err := db.Port(t.Context()); err != nil || port != 9100 {
		t.Fatalf("original port: %d, %v", port, err)
	}
}

func TestRejectIncompatibleSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	raw, err := OpenPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("CREATE TABLE original AS SELECT 42 AS value"); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{0, 9, schemaVersion + 1} {
		if _, err := raw.Exec(fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
			t.Fatal(err)
		}
		if db, err := Open(path); err == nil {
			db.Close()
			t.Fatalf("accepted mismatched schema %d", version)
		}
		checkMigrationVersion(t, raw, version)
	}
	var value int
	if err := raw.QueryRow("SELECT value FROM original").Scan(&value); err != nil || value != 42 {
		t.Fatalf("existing data: %d, %v", value, err)
	}
}

func TestMigrationSettingsCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	db := openStore(t, path)
	if _, err := db.db.Exec("DELETE FROM settings"); err != nil {
		t.Fatal(err)
	}
	if other, err := Open(path); !errors.Is(err, sql.ErrNoRows) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("missing settings: %v", err)
	}
	checkMigrationVersion(t, db.db, schemaVersion)
}
