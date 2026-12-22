package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"maps"
	"time"
)

// WAN 仅保存一份续算基准和每天一条汇总. 复用设备统计的无符号 64 位计数编码.
const wanSchema = `
CREATE TABLE IF NOT EXISTS wan_baseline (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  started TEXT NOT NULL, observed TEXT NOT NULL,
  boot_id TEXT NOT NULL CHECK (length(boot_id) = 36),
  device TEXT NOT NULL, ifindex INTEGER NOT NULL CHECK (ifindex >= 0),
  upload BLOB NOT NULL CHECK (length(upload) = 8),
  download BLOB NOT NULL CHECK (length(download) = 8)
) STRICT;
CREATE TABLE IF NOT EXISTS wan_daily (
  day TEXT PRIMARY KEY CHECK (length(day) = 10),
  upload BLOB NOT NULL CHECK (length(upload) = 8),
  download BLOB NOT NULL CHECK (length(download) = 8),
  incomplete INTEGER NOT NULL CHECK (incomplete IN (0, 1))
) STRICT, WITHOUT ROWID;
`

type WANBaseline struct {
	Started, Observed time.Time
	BootID, Device    string
	IfIndex           int
	TrafficCounts
}

type WANDay struct {
	TrafficCounts
	Incomplete bool
}

type WANHistory struct {
	Base  WANBaseline
	Daily map[string]WANDay
}

func readWAN(ctx context.Context, tx *sql.Tx) (WANHistory, error) {
	h := WANHistory{Daily: make(map[string]WANDay)}
	var started, observed string
	var up, down []byte
	base := &h.Base
	err := tx.QueryRowContext(ctx, `SELECT started,observed,boot_id,device,ifindex,upload,download
		FROM wan_baseline WHERE id = 1`).Scan(&started, &observed, &base.BootID, &base.Device, &base.IfIndex, &up, &down)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return WANHistory{}, err
	}
	if base.Started, err = time.Parse(time.RFC3339, started); err != nil {
		return WANHistory{}, err
	}
	if base.Observed, err = time.Parse(time.RFC3339, observed); err != nil {
		return WANHistory{}, err
	}
	if base.Observed.Before(base.Started) || len(up) != 8 || len(down) != 8 {
		return WANHistory{}, errTrafficArchive
	}
	base.Upload, base.Download = binary.BigEndian.Uint64(up), binary.BigEndian.Uint64(down)
	rows, err := tx.QueryContext(ctx, "SELECT day,upload,download,incomplete FROM wan_daily")
	if err != nil {
		return WANHistory{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var date string
		var day WANDay
		if err := rows.Scan(&date, &up, &down, &day.Incomplete); err != nil {
			return WANHistory{}, err
		}
		if _, err := time.Parse(time.DateOnly, date); err != nil || len(up) != 8 || len(down) != 8 {
			return WANHistory{}, errTrafficArchive
		}
		day.Upload, day.Download = binary.BigEndian.Uint64(up), binary.BigEndian.Uint64(down)
		h.Daily[date] = day
	}
	return h, rows.Err()
}

// WANHistory 在同一只读事务中取得累计值与对应基准, 避免读到整点提交前后的混合状态.
func (s *Store) WANHistory(ctx context.Context) (WANHistory, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return WANHistory{}, err
	}
	defer tx.Rollback()
	return readWAN(ctx, tx)
}

// UpdateWAN 先取得 SQLite 写锁再计算差量. 进程重启或多个采样任务同时运行时,
// 过期检测, 前一日结算, 当日累计, 基准更新及过期清理共用一个事务.
func (s *Store) UpdateWAN(ctx context.Context, oldest string, apply func(*WANHistory) bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	h, err := readWAN(ctx, tx)
	if err != nil {
		return err
	}
	before := maps.Clone(h.Daily)
	if !apply(&h) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM wan_daily WHERE day < ?", oldest); err != nil {
		return err
	}
	for date, day := range h.Daily {
		if old, ok := before[date]; date < oldest || ok && old == day {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO wan_daily(day,upload,download,incomplete) VALUES(?,?,?,?)`,
			date, trafficBytes(day.Upload), trafficBytes(day.Download), day.Incomplete); err != nil {
			return err
		}
	}
	b := h.Base
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO wan_baseline(id,started,observed,boot_id,device,ifindex,upload,download)
		VALUES(1,?,?,?,?,?,?,?)`, b.Started.Format(time.RFC3339), b.Observed.Format(time.RFC3339),
		b.BootID, b.Device, b.IfIndex, trafficBytes(b.Upload), trafficBytes(b.Download))
	if err != nil {
		return err
	}
	return tx.Commit()
}
