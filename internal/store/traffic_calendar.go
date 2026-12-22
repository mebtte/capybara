package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"time"
)

// 最新一天保存原始分界读数. 换日时原位替换为当天增量, 只保留一份未结算的快照.
const trafficCalendarSchema = `
CREATE TABLE IF NOT EXISTS traffic_calendar_days (
  day TEXT PRIMARY KEY CHECK(length(day)=10),
  captured TEXT NOT NULL,
  since TEXT NOT NULL,
  complete INTEGER NOT NULL CHECK(complete IN (0,1))
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS traffic_calendar_counts (
  day TEXT NOT NULL,
  mac TEXT NOT NULL CHECK(length(mac)=17 AND mac=lower(mac)),
  upload BLOB NOT NULL CHECK(length(upload)=8),
  download BLOB NOT NULL CHECK(length(download)=8),
  PRIMARY KEY(day,mac)
) STRICT, WITHOUT ROWID;
`

type TrafficCalendarDay struct {
	At, Since time.Time
	Complete  bool
	Rows      map[string]TrafficCounts
	Missing   map[string]bool
}

type TrafficCalendar struct {
	Latest string
	Days   map[string]*TrafficCalendarDay
}

// TrafficCalendar 在同一快照中读取分界与日统计. 列表按日期批量查询, 详情只取一个 MAC.
func (s *Store) TrafficCalendar(ctx context.Context, first, mac string) (TrafficCalendar, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TrafficCalendar{}, err
	}
	defer tx.Rollback()
	var c TrafficCalendar
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(day),'') FROM traffic_calendar_days").Scan(&c.Latest); err != nil || c.Latest == "" {
		return c, err
	}
	if first == "" || c.Latest < first {
		first = c.Latest
	}
	c.Days = make(map[string]*TrafficCalendarDay)
	query := `SELECT d.day,d.captured,d.since,d.complete,c.mac,c.upload,c.download
		FROM traffic_calendar_days d LEFT JOIN traffic_calendar_counts c ON d.day=c.day`
	args := []any{}
	if mac != "" {
		query += " AND c.mac=?"
		args = append(args, mac)
	}
	rows, err := tx.QueryContext(ctx, query+" WHERE d.day>=?", append(args, first)...)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var date, stamp, since string
		var address sql.NullString
		var up, down []byte
		var complete bool
		if err = rows.Scan(&date, &stamp, &since, &complete, &address, &up, &down); err != nil {
			return c, err
		}
		day := c.Days[date]
		if day == nil {
			at, e := time.Parse(time.RFC3339, stamp)
			start, e2 := time.Parse(time.RFC3339, since)
			if e != nil || e2 != nil || at.Format(time.DateOnly) != date || start.After(at) {
				return c, errTrafficArchive
			}
			day = &TrafficCalendarDay{At: at, Since: start, Complete: complete, Rows: make(map[string]TrafficCounts)}
			c.Days[date] = day
		}
		if address.Valid {
			if !validDeviceMAC(address.String) || len(up) != 8 || len(down) != 8 {
				return c, errTrafficArchive
			}
			value := TrafficCounts{binary.BigEndian.Uint64(up), binary.BigEndian.Uint64(down)}
			// 正常的零流量省略整行. 显式存储的零值仅标记该设备的分界计数回退.
			if value == (TrafficCounts{}) {
				if day.Missing == nil {
					day.Missing = make(map[string]bool)
				}
				day.Missing[address.String] = true
			} else {
				day.Rows[address.String] = value
			}
		}
	}
	if err = rows.Err(); err != nil {
		return c, err
	}
	return c, tx.Commit()
}

// AdvanceTrafficCalendar 将上期结算和新基准放入同一事务. 并发采样以首份为准, 失败可重复执行.
func (s *Store) AdvanceTrafficCalendar(ctx context.Context, previous string, next TrafficCalendarDay, finish func(map[string]TrafficReset) TrafficCalendarDay) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var latest string
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(day),'') FROM traffic_calendar_days").Scan(&latest); err != nil {
		return err
	}
	date := next.At.Format(time.DateOnly)
	if latest == date {
		return nil
	}
	if latest != previous || latest > date || next.Since.After(next.At) {
		return ErrTrafficArchiveConflict
	}
	if previous != "" {
		// 与单设备重置串行. 关闭旧日期时核对最新基准, 保留在采样期间提交的重置.
		resets, err := readTrafficResets(ctx, tx)
		if err != nil {
			return err
		}
		closed := finish(resets)
		if _, err = tx.ExecContext(ctx, "DELETE FROM traffic_calendar_counts WHERE day=?", previous); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE traffic_calendar_days SET complete=? WHERE day=?", closed.Complete, previous); err != nil {
			return err
		}
		if err = putCalendarCounts(ctx, tx, previous, closed); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO traffic_calendar_days VALUES(?,?,?,?)", date, next.At.Format(time.RFC3339), next.Since.Format(time.RFC3339), next.Complete); err != nil {
		return err
	}
	if err = putCalendarCounts(ctx, tx, date, next); err != nil {
		return err
	}
	oldest := next.At.AddDate(0, 0, -89).Format(time.DateOnly)
	for _, query := range []string{"DELETE FROM traffic_calendar_counts WHERE day<?", "DELETE FROM traffic_calendar_days WHERE day<?"} {
		if _, err = tx.ExecContext(ctx, query, oldest); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func putCalendarCounts(ctx context.Context, tx *sql.Tx, day string, data TrafficCalendarDay) error {
	insert := func(mac string, row TrafficCounts) error {
		if !validDeviceMAC(mac) {
			return errTrafficArchive
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO traffic_calendar_counts VALUES(?,?,?,?)", day, mac, trafficBytes(row.Upload), trafficBytes(row.Download))
		return err
	}
	for mac, row := range data.Rows {
		if row == (TrafficCounts{}) {
			continue
		}
		if err := insert(mac, row); err != nil {
			return err
		}
	}
	for mac := range data.Missing {
		if err := insert(mac, TrafficCounts{}); err != nil {
			return err
		}
	}
	return nil
}

// 非换日时只查询最新日期, 避免每小时把所有设备的基准读入内存.
func (s *Store) LatestTrafficCalendar(ctx context.Context) (string, error) {
	var day string
	err := s.db.QueryRowContext(ctx, "SELECT coalesce(max(day),'') FROM traffic_calendar_days").Scan(&day)
	return day, err
}
