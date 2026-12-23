package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"time"
)

// 重置基准属于本机的 nlbwmon 计数, 与可跨设备迁移的配置分别存储.
const trafficResetSchema = `
CREATE TABLE traffic_resets (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  reset_at INTEGER NOT NULL CHECK (reset_at > 0),
  reset_day TEXT NOT NULL CHECK (length(reset_day) = 10),
  upload BLOB NOT NULL CHECK (length(upload) = 8),
  download BLOB NOT NULL CHECK (length(download) = 8),
  pending INTEGER NOT NULL CHECK (pending IN (0, 1))
) STRICT, WITHOUT ROWID;
`

type TrafficReset struct {
	At       int64  // 路由器确认重置时的 Unix 秒数. 零值表示使用完整统计周期.
	Day      string // 重置周期在 nlbwmon 中的本地文件日期.
	Upload   uint64
	Download uint64
	Pending  bool // 实时计数恢复时再建立基准.
}

var errTrafficReset = errors.New("invalid device traffic reset")

func (r TrafficReset) valid() bool {
	if r.At <= 0 {
		return false
	}
	_, err := time.Parse(time.DateOnly, r.Day)
	return err == nil
}

// SQLite INTEGER 是有符号整数. 以定长大端字节保存计数器, 完整保留 uint64 精度.
func trafficBytes(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n) }

func (s *Store) SetTrafficReset(ctx context.Context, mac string, reset TrafficReset) error {
	if !validDeviceMAC(mac) || !reset.valid() {
		return errTrafficReset
	}
	// 和每日归档串行提交, 使重置前已归档和仍待归档的计数都遵循同一个重置时间.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setTrafficReset(ctx, tx, mac, reset); err != nil {
		return err
	}
	return tx.Commit()
}

func setTrafficReset(ctx context.Context, tx *sql.Tx, mac string, reset TrafficReset) error {
	// 采样损坏时仅登记请求. 保留已归档的每日统计, 等首份通过落盘检查的样本到达后一起提交.
	if !reset.Pending {
		if err := clearTrafficHistory(ctx, tx, mac); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO traffic_resets(mac,reset_at,reset_day,upload,download,pending) VALUES(?,?,?,?,?,?)
		ON CONFLICT(mac) DO UPDATE SET reset_at=excluded.reset_at, reset_day=excluded.reset_day,
		upload=excluded.upload, download=excluded.download, pending=excluded.pending`,
		mac, reset.At, reset.Day, trafficBytes(reset.Upload), trafficBytes(reset.Download), reset.Pending)
	return err
}

// 恢复采样时原子比对全部旧值, 保护用户在查询期间发起的新重置.
func (s *Store) CompareAndSwapTrafficReset(ctx context.Context, mac string, before, after TrafficReset) (bool, error) {
	if !validDeviceMAC(mac) || !before.valid() || !after.valid() {
		return false, errTrafficReset
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE traffic_resets SET reset_at=?, reset_day=?, upload=?, download=?, pending=?
		WHERE mac=? AND reset_at=? AND reset_day=? AND upload=? AND download=? AND pending=?`,
		after.At, after.Day, trafficBytes(after.Upload), trafficBytes(after.Download), after.Pending,
		mac, before.At, before.Day, trafficBytes(before.Upload), trafficBytes(before.Download), before.Pending)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	// 仅完成等待中的重置时清除该设备的每日统计. 迟到的请求和普通计数回退都保留历史.
	if before.Pending && !after.Pending {
		if err := clearTrafficHistory(ctx, tx, mac); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

const selectTrafficResets = "SELECT mac,reset_at,reset_day,upload,download,pending FROM traffic_resets"

func scanTrafficReset(row interface{ Scan(...any) error }) (string, TrafficReset, error) {
	var mac string
	var reset TrafficReset
	var upload, download []byte
	if err := row.Scan(&mac, &reset.At, &reset.Day, &upload, &download, &reset.Pending); err != nil {
		return "", TrafficReset{}, err
	}
	if !validDeviceMAC(mac) || !reset.valid() || len(upload) != 8 || len(download) != 8 {
		return "", TrafficReset{}, errTrafficReset
	}
	reset.Upload = binary.BigEndian.Uint64(upload)
	reset.Download = binary.BigEndian.Uint64(download)
	return mac, reset, nil
}

func (s *Store) TrafficReset(ctx context.Context, mac string) (TrafficReset, error) {
	return trafficReset(ctx, s.db, mac)
}

func trafficReset(ctx context.Context, q queryer, mac string) (TrafficReset, error) {
	if !validDeviceMAC(mac) {
		return TrafficReset{}, errTrafficReset
	}
	_, reset, err := scanTrafficReset(q.QueryRowContext(ctx, selectTrafficResets+" WHERE mac=?", mac))
	if errors.Is(err, sql.ErrNoRows) {
		return TrafficReset{}, nil
	}
	return reset, err
}

// 一次读取全部基准, 供后台汇总历史时按设备筛选有效日期.
func (s *Store) TrafficResets(ctx context.Context) (map[string]TrafficReset, error) {
	return readTrafficResets(ctx, s.db)
}

func readTrafficResets(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (map[string]TrafficReset, error) {
	rows, err := q.QueryContext(ctx, selectTrafficResets)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	resets := make(map[string]TrafficReset)
	for rows.Next() {
		mac, reset, err := scanTrafficReset(rows)
		if err != nil {
			return nil, err
		}
		resets[mac] = reset
	}
	return resets, rows.Err()
}

func clearTrafficHistory(ctx context.Context, tx *sql.Tx, mac string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM device_meter_counts WHERE day>'' AND mac=?", mac); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM traffic_daily WHERE mac=?", mac); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM traffic_calendar_counts WHERE mac=?", mac)
	return err
}
