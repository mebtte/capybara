package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"time"
)

// 保留第 10/11 版的基础结构, 启动迁移时统一添加按天存储所需的表和标记.
const trafficArchiveSchema = `
CREATE TABLE traffic_totals (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  upload BLOB NOT NULL CHECK (length(upload) = 8),
  download BLOB NOT NULL CHECK (length(download) = 8)
) STRICT, WITHOUT ROWID;
CREATE TABLE traffic_archive_days (
  day TEXT PRIMARY KEY CHECK (length(day) = 10),
  fingerprint TEXT NOT NULL CHECK (length(fingerprint) > 0)
) STRICT, WITHOUT ROWID;
`

type TrafficCounts struct {
	Upload   uint64
	Download uint64
}

type TrafficArchive struct {
	Version string
	Days    map[string]string
	// 已归档日期的空表表示零流量, nil 表示仅有旧版指纹, 等待原件补录.
	Daily map[string]map[string]TrafficCounts
}

var errTrafficArchive = errors.New("invalid traffic archive")

// cron 按待清理文件的日期查主键. 空串表示尚未提交, 归档时在写事务内再次核对.
func (s *Store) TrafficArchiveFingerprint(ctx context.Context, day string) (string, bool, error) {
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return "", false, errTrafficArchive
	}
	return archiveFingerprint(ctx, s.db, day)
}

func archiveFingerprint(ctx context.Context, q queryer, day string) (string, bool, error) {
	var saved string
	var daily bool
	err := q.QueryRowContext(ctx, "SELECT fingerprint,daily FROM traffic_archive_days WHERE day=?", day).Scan(&saved, &daily)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if saved == "" {
		return "", false, errTrafficArchive
	}
	return saved, daily, nil
}

// 清理和新增日期可能同时发生, 用有序的日期和归档标记核对扫描期间的变更.
func (s *Store) TrafficArchiveVersion(ctx context.Context) (string, error) {
	return archiveVersion(ctx, s.db)
}

func archiveVersion(ctx context.Context, q queryer) (string, error) {
	var version string
	err := q.QueryRowContext(ctx, `SELECT coalesce(group_concat(day || daily ORDER BY day),'') FROM traffic_archive_days`).Scan(&version)
	return version, err
}

// TrafficArchive 在同一快照中读取指纹和每日统计, 供统计任务排除已计入 SQLite 的原始文件.
func (s *Store) TrafficArchive(ctx context.Context) (TrafficArchive, error) {
	return s.TrafficArchiveRange(ctx, "", "")
}

// 列表只需前两个统计日. 用日期主键限定 [first, until), 保留整份归档版本供并发核对.
func (s *Store) TrafficArchiveRange(ctx context.Context, first, until string) (TrafficArchive, error) {
	var filter string
	var args []any
	if first != "" || until != "" {
		filter = " WHERE day >= ? AND day < ?"
		args = []any{first, until}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TrafficArchive{}, err
	}
	defer tx.Rollback()
	version, err := archiveVersion(ctx, tx)
	if err != nil {
		return TrafficArchive{}, err
	}
	days, err := tx.QueryContext(ctx, "SELECT day,fingerprint,daily FROM traffic_archive_days"+filter, args...)
	if err != nil {
		return TrafficArchive{}, err
	}
	defer days.Close()
	a := TrafficArchive{Version: version, Daily: make(map[string]map[string]TrafficCounts), Days: make(map[string]string)}
	for days.Next() {
		var day, fingerprint string
		var daily bool
		if err := days.Scan(&day, &fingerprint, &daily); err != nil {
			return TrafficArchive{}, err
		}
		if _, err := time.Parse(time.DateOnly, day); err != nil || fingerprint == "" {
			return TrafficArchive{}, errTrafficArchive
		}
		a.Days[day] = fingerprint
		if daily {
			a.Daily[day] = make(map[string]TrafficCounts)
		}
	}
	if err := days.Err(); err != nil {
		return TrafficArchive{}, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT day,mac,upload,download FROM traffic_daily"+filter, args...)
	if err != nil {
		return TrafficArchive{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var day, mac string
		var up, down []byte
		if err := rows.Scan(&day, &mac, &up, &down); err != nil {
			return TrafficArchive{}, err
		}
		if a.Daily[day] == nil || !validDeviceMAC(mac) || len(up) != 8 || len(down) != 8 {
			return TrafficArchive{}, errTrafficArchive
		}
		a.Daily[day][mac] = TrafficCounts{binary.BigEndian.Uint64(up), binary.BigEndian.Uint64(down)}
	}
	if err := rows.Err(); err != nil {
		return TrafficArchive{}, err
	}
	if err := tx.Commit(); err != nil {
		return TrafficArchive{}, err
	}
	return a, nil
}
