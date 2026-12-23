// Package traffic 汇总 nlbwmon 的当前计数和每日明细, 按设备保留最近 90 天的统计.
package traffic

import (
	"context"
	"errors"
	"sync"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

var (
	ErrNotDaily        = errors.New("traffic: nlbwmon is not configured for daily accounting")
	ErrResetStorage    = errors.New("traffic: could not save reset")
	ErrResetCheckpoint = errors.New("traffic: could not confirm saved device counters")
)

type Source interface {
	LocalTime(context.Context) (time.Time, error)
	TrafficDaily(context.Context) (bool, error)
	TrafficFiles(context.Context) (openwrt.TrafficFiles, error)
	TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error)
	CommitTraffic(ctx context.Context, day, mac string, baseline openwrt.Traffic) error
}

type ResetStore interface {
	TrafficCalendar(ctx context.Context, first, mac string) (store.TrafficCalendar, error)
	TrafficArchive(context.Context) (store.TrafficArchive, error)
	TrafficArchiveRange(ctx context.Context, first, until string) (store.TrafficArchive, error)
	TrafficArchiveVersion(context.Context) (string, error)
	CompareAndSwapTrafficReset(context.Context, string, store.TrafficReset, store.TrafficReset) (bool, error)
	TrafficReset(context.Context, string) (store.TrafficReset, error)
	TrafficResets(context.Context) (map[string]store.TrafficReset, error)
	SetTrafficReset(context.Context, string, store.TrafficReset) error
}

type DailyTraffic struct {
	Date  string `json:"date"`
	State string `json:"state"`
	openwrt.Traffic
}

type Report struct {
	LegacyUntil string          `json:"legacyUntil,omitempty"`
	MAC         string          `json:"mac"`
	Start       time.Time       `json:"start"`
	ResetAt     *time.Time      `json:"resetAt,omitempty"`
	Storage     *StorageWarning `json:"storage,omitempty"`
	Daily       []DailyTraffic  `json:"daily"`
	// 当天, 近 3 天, 近 7 天, 近 30 天和近 90 天. ready 为完整用量, 代理和 WiFi 的 incomplete 保留已确认用量.
	Totals [5]openwrt.Traffic `json:"totals"`
	States [5]string          `json:"states"`
}

type History struct {
	Resets ResetStore
	// 仅完成上次确认过的待重置请求时申请系统写锁. 普通采样保持独立.
	BeginResetRecovery func() func()
	resetMu            sync.Mutex

	mu         sync.Mutex
	cache      *archives
	done       chan struct{}
	cancel     context.CancelFunc
	closed     bool
	fault      string
	idle       *time.Timer
	idleAt     time.Time
	current    map[string]*deviceSample
	rateMu     sync.Mutex
	rates      rateSample
	meterRates meterRates
	storage    storageMonitor
}

type sample struct {
	at      time.Time
	row     openwrt.Traffic
	present bool
}

func (s sample) baseline() store.TrafficReset {
	return store.TrafficReset{
		At: s.at.Unix(), Day: cycleStart(s.at).Format(time.DateOnly),
		Upload: s.row.Upload, Download: s.row.Download,
	}
}

// 每日归档由所有设备共用. 单设备重置清除该设备的历史日统计, 以系统读数为增量起点.
// 当天数据格式损坏时先记下用户的重置意图, 以恢复后的第一份有效样本为起点.
func (h *History) Reset(ctx context.Context, src Source, mac string) (pending bool, err error) {
	h.resetMu.Lock()
	defer h.resetMu.Unlock()
	if h.Resets == nil {
		return false, ErrResetStorage
	}
	s, err := h.sample(ctx, src, mac, true, 0)
	pending = errors.Is(err, openwrt.ErrInvalidTrafficSample) && !s.at.IsZero()
	if err != nil && !pending {
		return false, err
	}
	reset := s.baseline()
	reset.Pending = pending
	if pending {
		reset.Upload, reset.Download = 0, 0
	}
	if h.Resets.SetTrafficReset(ctx, mac, reset) != nil {
		return false, ErrResetStorage
	}
	return pending, nil
}

// 仅在待重置或计数器回退时修正基准. 用旧值核对, 避免迟到的读取覆盖新的重置操作.
func (h *History) reconcile(ctx context.Context, mac string, s sample, old store.TrafficReset) (store.TrafficReset, error) {
	next := old
	if old.Pending {
		next = s.baseline()
	} else if s.present {
		next.Upload = min(old.Upload, s.row.Upload)
		next.Download = min(old.Download, s.row.Download)
	}
	if next == old {
		return old, nil
	}
	ok, err := h.Resets.CompareAndSwapTrafficReset(ctx, mac, old, next)
	if err != nil {
		return old, ErrResetStorage
	}
	if !ok {
		return h.Resets.TrafficReset(ctx, mac)
	}
	return next, nil
}

func (h *History) Report(ctx context.Context, src Source, mac string) (Report, error) {
	var reset store.TrafficReset
	var err error
	if h.Resets != nil {
		reset, err = h.Resets.TrafficReset(ctx, mac)
		if err != nil {
			return Report{}, err
		}
	}
	if reset.Pending {
		// 并发查询只让第一份有效样本触发落盘. 等待期间其它请求可能已完成重置.
		h.resetMu.Lock()
		defer h.resetMu.Unlock()
		reset, err = h.Resets.TrafficReset(ctx, mac)
		if err != nil {
			return Report{}, ErrResetStorage
		}
		if reset.Pending && h.BeginResetRecovery != nil {
			finish := h.BeginResetRecovery()
			if finish == nil {
				return Report{}, ErrResetCheckpoint
			}
			defer finish()
		}
	}
	s, err := h.sample(ctx, src, mac, reset.Pending, reset.At)
	if err != nil {
		return Report{}, err
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	// nlbwmon 的 /1 以 UTC 零点换日, 归档名使用该时刻在路由器上的本地日期.
	start := cycleStart(s.at)
	r := Report{MAC: mac, Start: start, Daily: []DailyTraffic{
		{Date: start.Format(time.DateOnly), State: ready, Traffic: s.row},
	}}
	if reset.At != 0 {
		if reset.Pending || reset.At >= start.Unix() {
			reset, err = h.reconcile(ctx, mac, s, reset)
			if err != nil || reset.Pending {
				return Report{}, ErrResetStorage
			}
		}
		at := time.Unix(reset.At, 0).In(s.at.Location())
		if resetAge(start, reset) < historyDays {
			r.ResetAt = &at
		}
		if !at.Before(start) {
			// 重置当期只检查目录和剩余空间, 各档统计直接取本期增量.
			h.includeStorage(ctx, src, &r)
			increment := delta(s.row, reset)
			r.Daily[0].Traffic = increment
			for i := range r.Totals {
				r.Totals[i], r.States[i] = increment, ready
			}
			return h.calendarReport(ctx, r, s, reset)
		}
	}
	r.Totals[0], r.States[0] = s.row, ready
	h.includeHistory(ctx, src, &r, reset)
	return h.calendarReport(ctx, r, s, reset)
}
