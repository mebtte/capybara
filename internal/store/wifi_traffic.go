package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"time"
)

// 热点共享统计起点和每日合计. 各频段的无线接口可独立重建, 分别记录上次读数.
const wifiTrafficSchema = `
CREATE TABLE IF NOT EXISTS wifi_traffic (
  id TEXT PRIMARY KEY CHECK(length(id)>0),
  started TEXT NOT NULL, observed TEXT NOT NULL
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS wifi_traffic_bands (
  id TEXT NOT NULL, band TEXT NOT NULL,
  observed TEXT NOT NULL, boot_id TEXT NOT NULL,
  device TEXT NOT NULL, ifindex INTEGER NOT NULL CHECK(ifindex>=0),
  upload BLOB NOT NULL CHECK(length(upload)=8),
  download BLOB NOT NULL CHECK(length(download)=8),
  PRIMARY KEY(id,band)
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS wifi_traffic_daily (
  id TEXT NOT NULL, day TEXT NOT NULL CHECK(length(day)=10),
  upload BLOB NOT NULL CHECK(length(upload)=8),
  download BLOB NOT NULL CHECK(length(download)=8),
  incomplete INTEGER NOT NULL CHECK(incomplete IN (0,1)),
  PRIMARY KEY(id,day)
) STRICT, WITHOUT ROWID;
`

type WiFiHistory struct {
	Started, Observed time.Time
	Bands             map[string]WANBaseline
	Daily             map[string]WANDay
}

// WiFiHistory 在同一快照中批量读取全部热点, 确保频段基准和日统计来自同一次提交.
func (s *Store) WiFiHistory(ctx context.Context) (map[string]*WiFiHistory, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return readWiFiTraffic(ctx, tx)
}

func readWiFiTraffic(ctx context.Context, tx *sql.Tx) (map[string]*WiFiHistory, error) {
	history := make(map[string]*WiFiHistory)
	rows, err := tx.QueryContext(ctx, "SELECT id,started,observed FROM wifi_traffic")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, start, observed string
		if err := rows.Scan(&id, &start, &observed); err != nil {
			return nil, err
		}
		since, e1 := time.Parse(time.RFC3339Nano, start)
		at, e2 := time.Parse(time.RFC3339Nano, observed)
		if e1 != nil || e2 != nil || at.Before(since) {
			return nil, errTrafficArchive
		}
		history[id] = &WiFiHistory{Started: since, Observed: at, Bands: make(map[string]WANBaseline), Daily: make(map[string]WANDay)}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT id,band,observed,boot_id,device,ifindex,upload,download FROM wifi_traffic_bands")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, band, observed string
		var b WANBaseline
		var up, down []byte
		if err := rows.Scan(&id, &band, &observed, &b.BootID, &b.Device, &b.IfIndex, &up, &down); err != nil {
			return nil, err
		}
		b.Observed, err = time.Parse(time.RFC3339Nano, observed)
		if err != nil || history[id] == nil || len(up) != 8 || len(down) != 8 {
			return nil, errTrafficArchive
		}
		b.Upload, b.Download = binary.BigEndian.Uint64(up), binary.BigEndian.Uint64(down)
		history[id].Bands[band] = b
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT id,day,upload,download,incomplete FROM wifi_traffic_daily")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, date string
		var day WANDay
		var up, down []byte
		if err := rows.Scan(&id, &date, &up, &down, &day.Incomplete); err != nil {
			return nil, err
		}
		if _, err := time.Parse(time.DateOnly, date); err != nil || history[id] == nil || len(up) != 8 || len(down) != 8 {
			return nil, errTrafficArchive
		}
		day.Upload, day.Download = binary.BigEndian.Uint64(up), binary.BigEndian.Uint64(down)
		history[id].Daily[date] = day
	}
	return history, rows.Err()
}
