package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// StatusHistorySeconds 是状态页的滚动窗口, 与按自然日结算的流量记录独立.
const StatusHistorySeconds = 24 * 60 * 60

const statusHistorySchema = `
CREATE TABLE IF NOT EXISTS status_history (
  minute INTEGER PRIMARY KEY,
  sample TEXT NOT NULL,
  counters TEXT NOT NULL
) STRICT;
`

type StatusTick struct {
	Busy, Idle uint64
}

type StatusLink struct {
	Device                   string
	Index                    int
	Uptime, Download, Upload uint64
}

type StatusCounters struct {
	Time int64
	Boot string
	CPU  *StatusTick
	WAN  *StatusLink
}

type Temperature struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Celsius float64 `json:"celsius"`
}

type StatusPoint struct {
	Time         int64              `json:"time"`
	CPU          *float64           `json:"cpu,omitempty"`
	Memory       *float64           `json:"memory,omitempty"`
	Download     *float64           `json:"download,omitempty"`
	Upload       *float64           `json:"upload,omitempty"`
	Temperatures map[string]float64 `json:"temperatures,omitempty"`
}

// RecordStatusSample 由独立进程调用, 一次事务处理全批样本、计数基准和过期清理.
func RecordStatusSample(ctx context.Context, path string, counters StatusCounters, point StatusPoint) error {
	db, err := OpenPrivate(path)
	if err != nil {
		return err
	}
	defer db.Close()
	return recordStatusSample(ctx, db, counters, point)
}

func recordStatusSample(ctx context.Context, db *sql.DB, current StatusCounters, point StatusPoint) error {
	if current.Time <= 0 {
		return errors.New("invalid status sample time")
	}
	minute := current.Time / 60
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var previous StatusCounters
	var latest int64
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT minute, counters FROM status_history ORDER BY minute DESC LIMIT 1`).Scan(&latest, &raw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case latest >= minute:
		// 重入和路由器校时回退时保留已记录的时段, 等时钟恢复后继续采样.
		if latest-minute <= StatusHistorySeconds/60 {
			return nil
		}
		// 长时间纠正后, 丢弃超出有效时间窗的旧时钟记录.
		if _, err := tx.ExecContext(ctx, `DELETE FROM status_history WHERE minute >= ?`, minute); err != nil {
			return err
		}
	default:
		if err := json.Unmarshal([]byte(raw), &previous); err != nil {
			return err
		}
	}

	point.Time = current.Time
	fillStatusRates(previous, current, &point)
	payload, err := json.Marshal(point)
	if err != nil {
		return err
	}
	baseline, err := json.Marshal(current)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM status_history WHERE minute <= ?`, minute-StatusHistorySeconds/60); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO status_history VALUES (?, ?, ?)`, minute, string(payload), string(baseline)); err != nil {
		return err
	}
	return tx.Commit()
}

// 使用相邻快照计算区间速率. 重启、漏采样和接口重连在对应曲线上留空.
func fillStatusRates(previous, current StatusCounters, point *StatusPoint) {
	elapsed := current.Time - previous.Time
	if previous.Boot == "" || previous.Boot != current.Boot || elapsed < 30 || elapsed > 90 {
		return
	}
	if a, b := previous.CPU, current.CPU; a != nil && b != nil && b.Busy >= a.Busy && b.Idle >= a.Idle {
		busy, idle := float64(b.Busy-a.Busy), float64(b.Idle-a.Idle)
		if total := busy + idle; total > 0 {
			value := 100 * busy / total
			point.CPU = &value
		}
	}
	if a, b := previous.WAN, current.WAN; a != nil && b != nil && a.Device == b.Device && a.Index == b.Index &&
		b.Uptime >= a.Uptime && b.Uptime >= uint64(elapsed-3) && b.Download >= a.Download && b.Upload >= a.Upload {
		download := float64(b.Download-a.Download) / float64(elapsed)
		upload := float64(b.Upload-a.Upload) / float64(elapsed)
		point.Download, point.Upload = &download, &upload
	}
}

// StatusHistory 支持分钟增量读取, 每次仍按路由器当前时间核对 24 小时边界.
func (s *Store) StatusHistory(ctx context.Context, now time.Time, after int64) ([]StatusPoint, error) {
	start := max(now.Unix()-StatusHistorySeconds, after)
	if after > now.Unix() {
		start = now.Unix() - StatusHistorySeconds
	}
	rows, err := s.db.QueryContext(ctx, `SELECT sample FROM status_history WHERE minute BETWEEN ? AND ? ORDER BY minute`,
		start/60, now.Unix()/60)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []StatusPoint{}
	for rows.Next() {
		var raw string
		var point StatusPoint
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &point); err != nil {
			return nil, err
		}
		if point.Time > start && point.Time <= now.Unix() {
			result = append(result, point)
		}
	}
	return result, rows.Err()
}
