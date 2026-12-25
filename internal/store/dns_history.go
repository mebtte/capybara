package store

import (
	"bytes"
	"compress/flate"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"time"

	"capybara/internal/dnsstats/model"
)

// 复用已有的小时归档汇总自然日, 短期明细仍按原有期限清理.
const dnsHistorySchema = `
CREATE TABLE IF NOT EXISTS dns_history (
 step INTEGER NOT NULL CHECK(step IN (60,300,3600)),
 at INTEGER NOT NULL,
 data BLOB NOT NULL,
 PRIMARY KEY(step,at)
) STRICT, WITHOUT ROWID;`

const dnsBucketLimit = 1 << 20

type dnsArchiveWindow struct{ step, keep int64 }

var dnsArchiveWindows = [...]dnsArchiveWindow{{60, 3600}, {300, 86400}, {3600, 90 * 86400}}

func (w dnsArchiveWindow) oldest(cutoff time.Time) int64 {
	oldest := cutoff.Unix() - w.keep
	if w.step == 3600 {
		// 夏令时回拨后的 90 个自然日可能比固定秒数多一小时.
		oldest = min(oldest, dnsMidnight(cutoff).AddDate(0, 0, -89).Unix())
	}
	return oldest
}

var (
	errDNSBucket      = errors.New("DNS 统计记录异常")
	errDNSBucketLarge = errors.New("单个 DNS 统计时间桶超过 1 MiB")
)

func validDNSBucket(row model.Minute) bool {
	return row.Healthy <= row.Checks && row.Blocked <= row.Queries &&
		row.Mapped <= row.Queries-row.Blocked && row.Allowed <= row.Queries-row.Blocked-row.Mapped
}

func (s *Store) ArchiveDNS(ctx context.Context, cutoff time.Time, rows []model.Minute) error {
	until := cutoff.Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO dns_history(step,at,data) VALUES(?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	var compressed bytes.Buffer
	writer, err := flate.NewWriter(&compressed, flate.BestSpeed)
	if err != nil {
		return err
	}
	for _, window := range dnsArchiveWindows {
		bins := map[int64]*model.Minute{}
		hours := map[int64]bool{}
		oldest := window.oldest(cutoff)
		for _, row := range rows {
			if row.At >= until || row.At < oldest {
				continue
			}
			if row.At%60 != 0 || !validDNSBucket(row) {
				return errDNSBucket
			}
			at := row.At - row.At%window.step
			if window.step == 3600 {
				// 半小时和 45 分钟时区的本地零点落在 UTC 小时内. 分开封存两天的计数和命中来源.
				hours[at] = true
				local := time.Unix(row.At, 0).In(cutoff.Location())
				at = max(at, dnsMidnight(local).Unix())
			}
			if bins[at] == nil {
				bins[at] = &model.Minute{At: at}
			}
			addDNSHistory(bins[at], row, window.step == 3600)
		}
		// 每次提交完整的 UTC 小时, 重试时同时覆盖该小时可能存在的跨日分段.
		for hour := range hours {
			if _, err := tx.ExecContext(ctx, "DELETE FROM dns_history WHERE step=3600 AND at>=? AND at<?", hour, hour+3600); err != nil {
				return err
			}
		}
		for at, row := range bins {
			// 压缩前后都按读取上限核对. 任意粒度超限时回滚本轮归档和清理.
			if !validDNSBucket(*row) {
				return errDNSBucket
			}
			row.Domains = limitDNSHistoryRanks(row.Domains, 8<<10)
			row.Devices = limitDNSHistoryRanks(row.Devices, 4<<10)
			err := encodeDNSBucket(row, &compressed, writer)
			if errors.Is(err, errDNSBucketLarge) && (len(row.Domains) > 0 || len(row.Devices) > 0) {
				// 排行是可选明细. 若空间不足, 优先提交查询量和规则命中.
				row.Domains, row.Devices = nil, nil
				err = encodeDNSBucket(row, &compressed, writer)
			}
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, window.step, at, compressed.Bytes()); err != nil {
				return err
			}
		}
	}
	if err := pruneDNS(ctx, tx, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}

// PruneDNS 供系统采样任务清理历史, 在 DNS 服务停止时仍按归档期限执行.
func (s *Store) PruneDNS(ctx context.Context, cutoff time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := pruneDNS(ctx, tx, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}

func pruneDNS(ctx context.Context, tx *sql.Tx, cutoff time.Time) error {
	for _, window := range dnsArchiveWindows {
		if _, err := tx.ExecContext(ctx, "DELETE FROM dns_history WHERE step=? AND at<?", window.step, window.oldest(cutoff)); err != nil {
			return err
		}
	}
	return nil
}

func encodeDNSBucket(row *model.Minute, compressed *bytes.Buffer, writer *flate.Writer) error {
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	if len(raw) > dnsBucketLimit {
		return errDNSBucketLarge
	}
	compressed.Reset()
	writer.Reset(compressed)
	if _, err := writer.Write(raw); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	if compressed.Len() > dnsBucketLimit {
		return errDNSBucketLarge
	}
	return nil
}

func dnsMidnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// 每次只解码一个时间桶. 旧版归档缺少排行字段时仍可读取基础统计.
func (s *Store) ReadDNS(ctx context.Context, step, start, until int64, add func(model.Minute)) error {
	step = min(step, int64(time.Hour/time.Second))
	if step <= 0 {
		return errDNSBucket
	}
	// SQLite 先检查 BLOB 长度, 超大行仅返回时间标记. 坏桶留空并继续读取后续时间段.
	rows, err := s.db.QueryContext(ctx, `SELECT at, CASE WHEN length(data)<=? THEN data END
		FROM dns_history WHERE step=? AND at>=? AND at<? ORDER BY at`, dnsBucketLimit, step, start, until)
	if err != nil {
		return err
	}
	defer rows.Close()
	var reader io.ReadCloser
	var damaged error
	for rows.Next() {
		var at int64
		var data []byte
		if err := rows.Scan(&at, &data); err != nil {
			return err
		}
		if len(data) == 0 || at%step != 0 && (step != 3600 || at%60 != 0) {
			damaged = errDNSBucket
			continue
		}
		buf := bytes.NewReader(data)
		if reader == nil {
			reader = flate.NewReader(buf)
			defer reader.Close()
		} else if err := reader.(flate.Resetter).Reset(buf, nil); err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(reader, dnsBucketLimit+1))
		var point model.Minute
		if err != nil || len(raw) > dnsBucketLimit || buf.Len() != 0 ||
			json.Unmarshal(raw, &point) != nil || point.At != at || !validDNSBucket(point) {
			damaged = errDNSBucket
			continue
		}
		add(point)
	}
	return errors.Join(damaged, rows.Err())
}
