package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"time"
)

// 代理按实际订阅 ID 与来源保存, 名称只用于展示. 空日期的行是本代计数基准,
// 其它日期仅存有流量的组合, 零流量和漏采由每日状态区分.
const proxyTrafficSchema = `
CREATE TABLE IF NOT EXISTS proxy_traffic_baseline (
  id INTEGER PRIMARY KEY CHECK(id=1),
  started TEXT NOT NULL, observed TEXT NOT NULL, epoch TEXT NOT NULL,
  enabled INTEGER NOT NULL CHECK(enabled IN (0,1))
) STRICT;
CREATE TABLE IF NOT EXISTS proxy_traffic_days (
  day TEXT PRIMARY KEY CHECK(length(day)=10),
  incomplete INTEGER NOT NULL CHECK(incomplete IN (0,1))
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS proxy_traffic_counts (
  day TEXT NOT NULL CHECK(length(day) IN (0,10)),
  source TEXT NOT NULL CHECK(length(source)=17 OR source IN ('dns','test','rules','update')),
  subscription TEXT NOT NULL CHECK(length(subscription)=17),
  upload BLOB NOT NULL CHECK(length(upload)=8),
  download BLOB NOT NULL CHECK(length(download)=8),
  PRIMARY KEY(day,source,subscription)
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS proxy_traffic_subscriptions (
  id TEXT PRIMARY KEY CHECK(length(id)=17),
  name TEXT NOT NULL,
  deleted TEXT NOT NULL CHECK(length(deleted) IN (0,10))
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS proxy_traffic_forgotten (
  mac TEXT PRIMARY KEY CHECK(length(mac)=17),
  name TEXT NOT NULL,
  day TEXT NOT NULL CHECK(length(day)=10)
) STRICT, WITHOUT ROWID;
CREATE TRIGGER IF NOT EXISTS proxy_traffic_reconnect AFTER INSERT ON device_history
  BEGIN DELETE FROM proxy_traffic_forgotten WHERE mac=NEW.mac; END;
`

type ProxyTrafficKey struct {
	Source, Subscription string
}

type ProxyTrafficLabel struct {
	Name, Deleted string
	IsAlias       bool
}

type ProxyTrafficCounts map[ProxyTrafficKey]TrafficCounts

type ProxyTrafficHistory struct {
	Started, Observed time.Time
	Epoch             string
	Enabled           bool
	Subscriptions     map[string]ProxyTrafficLabel
	Incomplete        map[string]bool
	Baseline          ProxyTrafficCounts
	Daily             map[string]ProxyTrafficCounts
}

// ProxyTrafficHistory 在同一只读事务中读取基准与历史, 确保两者来自同一次提交.
func (s *Store) ProxyTrafficHistory(ctx context.Context, first string) (ProxyTrafficHistory, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ProxyTrafficHistory{}, err
	}
	defer tx.Rollback()
	return readProxyTraffic(ctx, tx, first)
}

func readProxyTraffic(ctx context.Context, tx *sql.Tx, first string) (ProxyTrafficHistory, error) {
	h := ProxyTrafficHistory{
		Subscriptions: make(map[string]ProxyTrafficLabel), Incomplete: make(map[string]bool),
		Baseline: make(ProxyTrafficCounts), Daily: make(map[string]ProxyTrafficCounts),
	}
	var started, observed string
	err := tx.QueryRowContext(ctx, "SELECT started,observed,epoch,enabled FROM proxy_traffic_baseline WHERE id=1").
		Scan(&started, &observed, &h.Epoch, &h.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	if h.Started, err = time.Parse(time.RFC3339Nano, started); err != nil {
		return h, err
	}
	if h.Observed, err = time.Parse(time.RFC3339Nano, observed); err != nil || h.Observed.Before(h.Started) {
		return h, errTrafficArchive
	}
	// 写入时只读未结算日期和当前基准. 已结算日期沿用原记录.
	if first == "" {
		first = h.Observed.Format(time.DateOnly)
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,name,deleted FROM proxy_traffic_subscriptions")
	if err != nil {
		return h, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var label ProxyTrafficLabel
		if err := rows.Scan(&id, &label.Name, &label.Deleted); err != nil {
			return h, err
		}
		h.Subscriptions[id] = label
	}
	if err := rows.Err(); err != nil {
		return h, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT day,incomplete FROM proxy_traffic_days WHERE day>=?", first)
	if err != nil {
		return h, err
	}
	defer rows.Close()
	for rows.Next() {
		var day string
		var gap bool
		if err := rows.Scan(&day, &gap); err != nil {
			return h, err
		}
		h.Incomplete[day] = gap
		h.Daily[day] = make(ProxyTrafficCounts)
	}
	if err := rows.Err(); err != nil {
		return h, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT day,source,subscription,upload,download
		FROM proxy_traffic_counts WHERE day='' OR day>=?`, first)
	if err != nil {
		return h, err
	}
	defer rows.Close()
	for rows.Next() {
		var day string
		var key ProxyTrafficKey
		var up, down []byte
		if err := rows.Scan(&day, &key.Source, &key.Subscription, &up, &down); err != nil {
			return h, err
		}
		counts := h.Baseline
		if day != "" {
			counts = h.Daily[day]
		}
		if counts == nil || len(up) != 8 || len(down) != 8 {
			return h, errTrafficArchive
		}
		counts[key] = TrafficCounts{Upload: binary.BigEndian.Uint64(up), Download: binary.BigEndian.Uint64(down)}
	}
	return h, rows.Err()
}
