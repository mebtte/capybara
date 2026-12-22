package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
)

const (
	rateReuse  = 1800 * time.Millisecond // 为 2 秒轮询留出调度偏差.
	rateMaxGap = 6 * time.Second
)

type Rate struct {
	Download float64 `json:"download"`
	Upload   float64 `json:"upload"`
}

type rateCounter struct {
	openwrt.Traffic
	present bool
}

func rateReading(current map[string]openwrt.Traffic, mac string) rateCounter {
	row, ok := current[mac]
	return rateCounter{Traffic: row, present: ok}
}

type rateSample struct {
	at       time.Time
	counters map[string]rateCounter
	values   map[string]Rate
}

// 首次打开列表时复用近7天汇总的当日读数. 常规列表刷新保持独立的两秒速率采样节奏.
func (h *History) seedRates(at time.Time, rows []openwrt.Device, current map[string]openwrt.Traffic) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || at.Sub(h.rates.at) < rateMaxGap {
		return
	}
	counters := make(map[string]rateCounter)
	for _, row := range rows {
		if row.Online {
			counters[row.MAC] = rateReading(current, row.MAC)
		}
	}
	if len(counters) > 0 {
		h.touchLocked()
		h.rates = rateSample{at: at, counters: counters}
	}
}

// 同一轮询周期内所有浏览器共用一次 nlbwmon 查询. 独立的采样锁让详情与设备历史可继续读取.
func (h *History) Rates(ctx context.Context, src Source, online []string) (map[string]Rate, error) {
	h.rateMu.Lock()
	defer h.rateMu.Unlock()
	h.mu.Lock()
	if h.closed || ctx.Err() != nil {
		h.mu.Unlock()
		return nil, context.Canceled
	}
	at := time.Now()
	prev := h.rates
	h.mu.Unlock()
	if at.Sub(prev.at) < rateReuse && sameCycle(prev.at.UTC(), at.UTC()) {
		result := make(map[string]Rate)
		for _, mac := range online {
			if rate, ok := prev.values[mac]; ok {
				result[mac] = rate
			}
		}
		return result, nil
	}
	daily, err := src.TrafficDaily(ctx)
	if err != nil {
		h.discardMismatchedCache(err)
		return nil, err
	}
	if !daily {
		return nil, ErrNotDaily
	}
	at = time.Now()
	current, err := src.TrafficDay(ctx, "")
	if err != nil {
		h.discardMismatchedCache(err)
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || ctx.Err() != nil {
		return nil, context.Canceled
	}
	// 较新的列表采样或缓存清理始终优先. 跨日查询的计数归属不确定, 等下一次采样.
	if h.rates.at != prev.at || !sameCycle(at.UTC(), time.Now().UTC()) {
		return map[string]Rate{}, nil
	}
	h.touchLocked()
	h.rates = prev.next(at, online, current)
	return h.rates.values, nil
}

func (prev rateSample) next(at time.Time, online []string, current map[string]openwrt.Traffic) rateSample {
	next := rateSample{at: at, counters: make(map[string]rateCounter, len(online)), values: make(map[string]Rate, len(online))}
	elapsed := at.Sub(prev.at)
	// 按实际采样间隔计算字节/秒. 换日, 计数回退和长时间停留在后台后建立新基线.
	valid := elapsed > 0 && elapsed <= rateMaxGap && sameCycle(prev.at.UTC(), at.UTC())
	for _, mac := range online {
		now := rateReading(current, mac)
		next.counters[mac] = now
		old, ok := prev.counters[mac]
		// 计数项刚恢复时重新采样, 避免把一整天的累计流量当成短时间内的增量.
		if valid && ok && now.present == old.present && now.Download >= old.Download && now.Upload >= old.Upload {
			next.values[mac] = Rate{
				Download: float64(now.Download-old.Download) / elapsed.Seconds(),
				Upload:   float64(now.Upload-old.Upload) / elapsed.Seconds(),
			}
		}
	}
	return next
}
