package traffic

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const (
	refreshInterval = 5 * time.Minute
	retryInterval   = 30 * time.Second
	batchSize       = 64
)

// 采样请求只读取缓存. 所有设备共用一个归档任务, 耗时的系统查询始终在锁外完成.
func (h *History) includeHistory(ctx context.Context, src Source, r *Report, reset store.TrafficReset) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.touchLocked()
	now := time.Now()
	cycle := r.Start.Format(time.RFC3339)
	a := h.cache
	// 校时后可能回到相同周期. 重置基准变化时, 重新核对原始文件和已归档日统计.
	resetChanged := a != nil && a.listed && a.resets[r.MAC] != reset
	if a == nil || a.cycle != cycle || resetChanged || (h.done == nil && !a.expires.IsZero() && !now.Before(a.expires)) {
		if h.cancel != nil {
			h.cancel()
		}
		a = &archives{cycle: cycle}
		h.cache = a
	}
	if h.done == nil && !now.Before(a.nextTry) {
		// 正常归档已计入汇总, 重试只补读失败的日期, 每个日期最多计入一次.
		if len(a.queue) == 0 && len(a.failed) > 0 {
			a.queue, a.failed, a.retrying = a.failed, nil, true
		}
		h.startScanLocked(ctx, src, a, r.Start)
	}
	r.Storage = h.storage.warning
	a.fill(r, resetAge(r.Start, reset))
}

func (h *History) startScanLocked(ctx context.Context, src Source, a *archives, start time.Time) {
	job, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	h.done, h.cancel = make(chan struct{}), cancel
	go h.scan(job, src, a, start)
}

func (h *History) scan(ctx context.Context, src Source, a *archives, start time.Time) {
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.cancel()
		close(h.done)
		h.cancel, h.done = nil, nil
	}()
	if a == nil || !a.listed {
		files, err := src.TrafficFiles(ctx)
		if h.discardMismatchedCache(err) {
			return
		}
		queue := orderedDays(start, files.Days)
		h.mu.Lock()
		if ctx.Err() == nil && !h.closed {
			h.storage.update(ctx, files, queue, err)
		}
		h.mu.Unlock()
		if a == nil {
			return
		}
		var resets map[string]store.TrafficReset
		if err == nil && h.Resets != nil {
			resets, err = h.Resets.TrafficResets(ctx)
		}
		// 先列文件, 再在同一个 SQLite 快照中读取日统计和完成日期. 已提交但
		// 上次未及清理的文件只使用 SQLite 结果, 防止断电后的重复统计.
		var saved store.TrafficArchive
		var archiveErr error
		if err == nil && h.Resets != nil {
			saved, archiveErr = h.Resets.TrafficArchive(ctx)
		}
		h.mu.Lock()
		if h.cache != a || h.closed {
			h.mu.Unlock()
			return
		}
		if err != nil {
			a.listFailed, a.nextTry = true, time.Now().Add(retryInterval)
			h.mu.Unlock()
			h.logResult(ctx, "archive_list", 0)
			return
		}
		a.listed, a.listFailed, a.resets = true, false, resets
		a.archiveFailed = archiveErr != nil
		a.loadDays(start, queue, saved)
		h.mu.Unlock()
	}

	// 限定一次后台任务的时间和读取量. 大量归档由后续轮询接续, 页面关闭后停止追加工作.
	for range batchSize {
		if len(a.queue) == 0 || ctx.Err() != nil {
			break
		}
		day := a.queue[0]
		rows, err := src.TrafficDay(ctx, day.name)
		if h.discardMismatchedCache(err) {
			return
		}
		// 最后一个待汇总的过期文件可能在扫描期间被 cron 移入 SQLite.
		// 发布统计前核对进度, 有新提交时用下一次轮询重新建立一致的快照.
		var checkErr error
		if h.Resets != nil && day.age >= retainedDays && len(a.queue) == 1 {
			var latest string
			latest, checkErr = h.Resets.TrafficArchiveVersion(ctx)
			if checkErr == nil && latest != a.version {
				h.mu.Lock()
				if h.cache == a {
					h.cache = nil
				}
				h.mu.Unlock()
				return
			}
		}
		h.mu.Lock()
		if h.cache != a || h.closed {
			h.mu.Unlock()
			return
		}
		a.queue = a.queue[1:]
		a.archiveFailed = a.archiveFailed || checkErr != nil
		if err != nil {
			a.failed = append(a.failed, day)
			a.days[day.age].state = incomplete
		} else {
			a.merge(day, rows)
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	if h.cache != a || h.closed {
		h.mu.Unlock()
		return
	}
	if len(a.queue) == 0 {
		if !a.retrying {
			a.expires = time.Now().Add(refreshInterval)
		}
		if a.archiveFailed {
			a.expires = time.Now().Add(retryInterval)
		}
		a.retrying = false
		a.nextTry = a.expires
		if len(a.failed) > 0 {
			a.nextTry = time.Now().Add(retryInterval)
		}
	}
	h.mu.Unlock()
	if a.archiveFailed {
		h.logResult(ctx, "database", 0)
	} else if len(a.failed) > 0 {
		h.logResult(ctx, "archive_day", len(a.failed))
	} else if len(a.queue) == 0 {
		h.logResult(ctx, "", 0)
	}
}

// 归档任务串行执行. 只记录失败类型的变化和恢复, 保留触发查询的请求编号.
func (h *History) logResult(ctx context.Context, reason string, count int) {
	if reason == h.fault {
		return
	}
	h.fault = reason
	if reason == "" {
		diagnostics.Info(ctx, "traffic.archive", "recovered")
	} else {
		diagnostics.Warn(ctx, "traffic.archive", "failed", diagnostics.Reason(reason), slog.Int("count", count))
	}
}

// 运行参数变化会影响整份缓存. 即使服务由外部修复, 也要从新的统计目录重新汇总.
func (h *History) discardMismatchedCache(err error) bool {
	if !errors.Is(err, openwrt.ErrNLBWMismatch) {
		return false
	}
	h.Invalidate()
	return true
}
