package store

import (
	"context"
	"database/sql"
	"maps"
	"time"
)

// UpdateWiFiTraffic 在 SQLite 写锁内按最新基准续算. 整点任务和服务启停并发时,
// 热点汇总, 各频段的基准更新及过期清理共用一个事务.
func (s *Store) UpdateWiFiTraffic(ctx context.Context, oldest string, apply func(map[string]*WiFiHistory) bool) error {
	if _, err := time.Parse(time.DateOnly, oldest); err != nil {
		return errTrafficArchive
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	history, err := readWiFiTraffic(ctx, tx)
	if err != nil {
		return err
	}
	before := make(map[string]WiFiHistory, len(history))
	for id, h := range history {
		old := *h
		old.Bands, old.Daily = maps.Clone(h.Bands), maps.Clone(h.Daily)
		before[id] = old
	}
	if !apply(history) {
		return nil
	}
	// 按路由器本地日期清理, 保留期内暂时离线的热点仍可续算.
	if _, err := tx.ExecContext(ctx, "DELETE FROM wifi_traffic_daily WHERE day<?", oldest); err != nil {
		return err
	}
	for id := range before {
		if h := history[id]; h != nil && h.Observed.Format(time.DateOnly) >= oldest {
			continue
		}
		for _, query := range []string{
			"DELETE FROM wifi_traffic_bands WHERE id=?",
			"DELETE FROM wifi_traffic_daily WHERE id=?",
			"DELETE FROM wifi_traffic WHERE id=?",
		} {
			if _, err := tx.ExecContext(ctx, query, id); err != nil {
				return err
			}
		}
	}
	for id, h := range history {
		if h == nil || h.Observed.Format(time.DateOnly) < oldest {
			continue
		}
		if err := writeWiFiTraffic(ctx, tx, id, oldest, before[id], h); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// 只写变化的日期和频段. 移除单个频段时保留已经计入热点的流量.
func writeWiFiTraffic(ctx context.Context, tx *sql.Tx, id, oldest string, old WiFiHistory, h *WiFiHistory) error {
	if h.Observed.Before(h.Started) {
		return errTrafficArchive
	}
	if old.Started != h.Started || old.Observed != h.Observed {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO wifi_traffic VALUES(?,?,?)",
			id, h.Started.Format(time.RFC3339Nano), h.Observed.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	for band := range old.Bands {
		if _, ok := h.Bands[band]; !ok {
			if _, err := tx.ExecContext(ctx, "DELETE FROM wifi_traffic_bands WHERE id=? AND band=?", id, band); err != nil {
				return err
			}
		}
	}
	for band, b := range h.Bands {
		if previous, ok := old.Bands[band]; ok && previous == b {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO wifi_traffic_bands VALUES(?,?,?,?,?,?,?,?)",
			id, band, b.Observed.Format(time.RFC3339Nano), b.BootID, b.Device, b.IfIndex, trafficBytes(b.Upload), trafficBytes(b.Download)); err != nil {
			return err
		}
	}
	for date, day := range h.Daily {
		if previous, ok := old.Daily[date]; date < oldest || ok && previous == day {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO wifi_traffic_daily VALUES(?,?,?,?,?)",
			id, date, trafficBytes(day.Upload), trafficBytes(day.Download), day.Incomplete); err != nil {
			return err
		}
	}
	return nil
}
