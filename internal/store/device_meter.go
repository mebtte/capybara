package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"time"
)

// 每日只写有增量的 MAC, 空日期保存本代内核基准. 用独立日标记区分零流量和缺少采样.
const deviceMeterSchema = `
CREATE TABLE IF NOT EXISTS device_meter (
  id INTEGER PRIMARY KEY CHECK(id=1),
  started TEXT NOT NULL, observed TEXT NOT NULL, epoch TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS device_meter_days (
  day TEXT PRIMARY KEY CHECK(length(day)=10),
  incomplete INTEGER NOT NULL CHECK(incomplete IN (0,1))
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS device_meter_counts (
  day TEXT NOT NULL CHECK(length(day) IN (0,10)),
  mac TEXT NOT NULL CHECK(length(mac)=17 AND mac=lower(mac)),
  counts BLOB NOT NULL CHECK(length(counts)=48),
  PRIMARY KEY(day,mac)
) STRICT, WITHOUT ROWID;
`

type MeterKey struct{ Day, MAC string }
type MeterCounts struct{ Internet, LAN, Legacy TrafficCounts }
type DeviceMeterHistory struct {
	Started, Observed time.Time
	Epoch             string
	Incomplete        map[string]bool
	Counts            map[MeterKey]MeterCounts
	Resets            map[string]TrafficReset
}

// 只读预览与定时采样共用历史快照. 详情仅取当前 MAC, 列表只取所需的日期.
func (s *Store) DeviceMeterHistory(ctx context.Context, first, mac string) (DeviceMeterHistory, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DeviceMeterHistory{}, err
	}
	defer tx.Rollback()
	h, err := readDeviceMeter(ctx, tx, first, mac)
	if err != nil || h.Started.IsZero() {
		return h, err
	}
	if mac == "" {
		h.Resets, err = readTrafficResets(ctx, tx)
	} else {
		var reset TrafficReset
		reset, err = trafficReset(ctx, tx, mac)
		h.Resets = map[string]TrafficReset{mac: reset}
	}
	return h, err
}

func readDeviceMeter(ctx context.Context, tx *sql.Tx, first, mac string) (DeviceMeterHistory, error) {
	h := DeviceMeterHistory{Incomplete: map[string]bool{}, Counts: map[MeterKey]MeterCounts{}}
	var started, observed string
	err := tx.QueryRowContext(ctx, "SELECT started,observed,epoch FROM device_meter WHERE id=1").Scan(&started, &observed, &h.Epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	h.Started, err = time.Parse(time.RFC3339, started)
	if err != nil {
		return h, err
	}
	h.Observed, err = time.Parse(time.RFC3339, observed)
	if err != nil || h.Observed.Before(h.Started) || h.Epoch == "" {
		return h, errTrafficArchive
	}
	if first == "" {
		first = h.Observed.Format(time.DateOnly)
	}
	days, err := tx.QueryContext(ctx, "SELECT day,incomplete FROM device_meter_days WHERE day>=?", first)
	if err != nil {
		return h, err
	}
	defer days.Close()
	for days.Next() {
		var d string
		var gap bool
		if err := days.Scan(&d, &gap); err != nil {
			return h, err
		}
		h.Incomplete[d] = gap
	}
	if err := days.Err(); err != nil {
		return h, err
	}
	query := "SELECT day,mac,counts FROM device_meter_counts WHERE (day='' OR day>=?)"
	args := []any{first}
	if mac != "" {
		query += " AND mac=?"
		args = append(args, mac)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return h, err
	}
	defer rows.Close()
	for rows.Next() {
		var k MeterKey
		var b []byte
		if err := rows.Scan(&k.Day, &k.MAC, &b); err != nil {
			return h, err
		}
		if len(b) != 48 || !validDeviceMAC(k.MAC) {
			return h, errTrafficArchive
		}
		v := binary.BigEndian.Uint64
		h.Counts[k] = MeterCounts{TrafficCounts{Upload: v(b), Download: v(b[8:])}, TrafficCounts{Upload: v(b[16:]), Download: v(b[24:])}, TrafficCounts{Upload: v(b[32:]), Download: v(b[40:])}}
	}
	return h, rows.Err()
}

// 首次切换前读取一次旧口径当日值. 此后整点任务直接读取内核计数.
func (s *Store) HasDeviceMeter(ctx context.Context) (bool, error) {
	var active bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM device_meter)").Scan(&active)
	return active, err
}
