package store

import (
	"context"
	"maps"
	"time"
)

// UpdateProxyTraffic 在取得写锁后重新读基准. 服务与 cron 的并发采样、换日和过期清理
// 共用同一事务, 中断后可用相同的累积计数重新结算.
func (s *Store) UpdateProxyTraffic(ctx context.Context, oldest string, apply func(*ProxyTrafficHistory) bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	h, err := readProxyTraffic(ctx, tx, "")
	if err != nil {
		return err
	}
	labels, gaps := maps.Clone(h.Subscriptions), maps.Clone(h.Incomplete)
	old := map[string]ProxyTrafficCounts{"": maps.Clone(h.Baseline)}
	for date, counts := range h.Daily {
		old[date] = maps.Clone(counts)
	}
	if !apply(&h) {
		return nil
	}
	for _, query := range []string{
		"DELETE FROM proxy_traffic_days WHERE day<?",
		"DELETE FROM proxy_traffic_counts WHERE day>'' AND day<?",
		"DELETE FROM proxy_traffic_forgotten WHERE day<?",
		"DELETE FROM proxy_traffic_subscriptions WHERE deleted>'' AND deleted<?",
	} {
		if _, err := tx.ExecContext(ctx, query, oldest); err != nil {
			return err
		}
	}
	for id, label := range h.Subscriptions {
		if labels[id] == label || label.Deleted != "" && label.Deleted < oldest {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO proxy_traffic_subscriptions VALUES(?,?,?)",
			id, label.Name, label.Deleted); err != nil {
			return err
		}
	}
	for day, gap := range h.Incomplete {
		if prev, ok := gaps[day]; day < oldest || ok && gap == prev {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO proxy_traffic_days VALUES(?,?)", day, gap); err != nil {
			return err
		}
	}
	// 计数代切换后清理退出的组合. 同一代中只更新本次有变化的行.
	for key := range old[""] {
		if _, ok := h.Baseline[key]; !ok {
			if _, err := tx.ExecContext(ctx, "DELETE FROM proxy_traffic_counts WHERE day='' AND source=? AND subscription=?",
				key.Source, key.Subscription); err != nil {
				return err
			}
		}
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO proxy_traffic_counts VALUES(?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	h.Daily[""] = h.Baseline
	for day, counts := range h.Daily {
		if day != "" && day < oldest {
			continue
		}
		for key, row := range counts {
			if old[day][key] == row {
				continue
			}
			if _, err := stmt.ExecContext(ctx, day, key.Source, key.Subscription, trafficBytes(row.Upload), trafficBytes(row.Download)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO proxy_traffic_baseline VALUES(1,?,?,?,?)",
		h.Started.Format(time.RFC3339Nano), h.Observed.Format(time.RFC3339Nano), h.Epoch, h.Enabled); err != nil {
		return err
	}
	return tx.Commit()
}
