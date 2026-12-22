package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrTrafficArchiveConflict = errors.New("traffic archive fingerprint changed")

// ArchiveTrafficDay 按路由器上的文件日期一次提交所有设备的增量与指纹. 事务成功后调用方可清理对应文件.
func (s *Store) ArchiveTrafficDay(ctx context.Context, day, fingerprint string, rows map[string]TrafficCounts) error {
	if _, err := time.Parse(time.DateOnly, day); err != nil || fingerprint == "" {
		return errTrafficArchive
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	saved, daily, err := archiveFingerprint(ctx, tx, day)
	if err != nil {
		return err
	}
	if saved != "" {
		if saved != fingerprint {
			return ErrTrafficArchiveConflict
		}
		if daily {
			return tx.Commit()
		}
	}
	// 已结算的自然日只保留原件指纹用于清理重试, 避免再保存一份整日设备流量.
	var closed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM traffic_calendar_days
		WHERE day=? AND complete=1 AND day<(SELECT max(day) FROM traffic_calendar_days))`, day).Scan(&closed); err != nil {
		return err
	}
	if closed {
		if saved == "" {
			if _, err = tx.ExecContext(ctx, "INSERT INTO traffic_archive_days(day,fingerprint,daily) VALUES(?,?,0)", day, fingerprint); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	// 旧版留下了已提交的指纹且原件仍在时, 用同一文件补齐当天明细.
	if _, err := tx.ExecContext(ctx, `INSERT INTO traffic_archive_days(day,fingerprint,daily) VALUES(?,?,1)
		ON CONFLICT(day) DO UPDATE SET daily=1`, day, fingerprint); err != nil {
		return err
	}
	for mac, counts := range rows {
		if err := addTraffic(ctx, tx, mac, day, counts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func addTraffic(ctx context.Context, tx *sql.Tx, mac, day string, counts TrafficCounts) error {
	// 在写锁内读取最新基准. 重置之前的周期跳过, 重置当日按方向分别扣除基准.
	reset, err := trafficReset(ctx, tx, mac)
	if err != nil {
		return err
	}
	// 以重置时的本地文件名为准, 防止后续调整时区将基准错扣到相邻日期.
	if reset.Pending || day < reset.Day {
		return nil
	}
	if day == reset.Day {
		counts.Upload -= min(reset.Upload, counts.Upload)
		counts.Download -= min(reset.Download, counts.Download)
	}
	if counts == (TrafficCounts{}) {
		return nil
	}

	_, err = tx.ExecContext(ctx, "INSERT INTO traffic_daily(day,mac,upload,download) VALUES(?,?,?,?)",
		day, mac, trafficBytes(counts.Upload), trafficBytes(counts.Download))
	return err
}
