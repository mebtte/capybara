package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// 日期和 MAC 共同定位一对计数. 计数沿用重置基准的八字节编码.
const trafficDailySchema = `
CREATE TABLE IF NOT EXISTS traffic_daily (
  day TEXT NOT NULL CHECK (length(day) = 10),
  mac TEXT NOT NULL CHECK (length(mac) = 17 AND mac = lower(mac)),
  upload BLOB NOT NULL CHECK (length(upload) = 8),
  download BLOB NOT NULL CHECK (length(download) = 8),
  PRIMARY KEY(day,mac)
) STRICT, WITHOUT ROWID;
`

func migrateTrafficArchive(tx *sql.Tx) error {
	// 旧版累计缺少每日明细. 保留旧版表结构和原件指纹, 可用的原件在归档任务中补录.
	var hasDaily, hasTotals bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('traffic_archive_days') WHERE name='daily'),
		EXISTS(SELECT 1 FROM traffic_totals)`).Scan(&hasDaily, &hasTotals); err != nil {
		return err
	}
	if !hasDaily {
		if _, err := tx.Exec("ALTER TABLE traffic_archive_days ADD COLUMN daily INTEGER NOT NULL DEFAULT 0 CHECK (daily IN (0, 1))"); err != nil {
			return err
		}
	}
	if hasTotals {
		if _, err := tx.Exec("DELETE FROM traffic_totals"); err != nil {
			return err
		}
	}
	_, err := tx.Exec(trafficDailySchema + trafficCalendarSchema)
	return err
}

// PruneTraffic 先释放过期日统计占用的页, 供本轮写入复用. 仍有待核对原件时只保留指纹.
// keep 为 nil 表示受管目录尚未核实, 空切片表示已核实所有过期原件均已清理.
func (s *Store) PruneTraffic(ctx context.Context, oldest string, keep []string) error {
	if _, err := time.Parse(time.DateOnly, oldest); err != nil {
		return errTrafficArchive
	}
	held, err := json.Marshal(keep)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM traffic_daily WHERE day < ?", oldest); err != nil {
		return err
	}
	if keep != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM traffic_archive_days
			WHERE day < ? AND day NOT IN (SELECT value FROM json_each(?))`, oldest, string(held)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE traffic_archive_days SET daily=0 WHERE day < ? AND daily=1", oldest); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM traffic_resets WHERE reset_day < ? AND pending=0", oldest); err != nil {
		return err
	}
	return tx.Commit()
}
