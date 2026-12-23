package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type meterRates struct {
	epoch   string
	samples map[string]rateSample
}

// 同一轮查询只取一次四项绝对计数. 各分类独立差分, 设备漫游或切换查看分类时沿用同一组样本.
func (h *History) DeviceRates(ctx context.Context, src Source, db *store.Store, online []string, scope string) (map[string]Rate, error) {
	reader, ok := src.(DeviceMeterSource)
	if ok {
		var err error
		ok, err = db.HasDeviceMeter(ctx)
		if err != nil {
			return nil, err
		}
	}
	if !ok {
		if scope != "" {
			return map[string]Rate{}, nil
		}
		return h.Rates(ctx, src, online)
	}
	h.rateMu.Lock()
	defer h.rateMu.Unlock()
	h.mu.Lock()
	prev := h.meterRates
	h.mu.Unlock()
	now := time.Now()
	if now.Sub(prev.samples[scope].at) >= rateReuse {
		snap, err := reader.DeviceMeter(ctx)
		if err != nil {
			return nil, err
		}
		next := meterRates{epoch: snap.Epoch, samples: map[string]rateSample{}}
		if prev.epoch != snap.Epoch {
			prev = meterRates{}
		}
		for _, key := range []string{"", "trafficInternet", "trafficLAN"} {
			current := make(map[string]openwrt.Traffic, len(online))
			for _, mac := range online {
				row := snap.Rows[mac]
				switch key {
				case "trafficInternet":
					current[mac] = row.Internet
				case "trafficLAN":
					current[mac] = row.LAN
				default:
					sum := total{bytes: row.Internet}
					sum.add(row.LAN)
					if !sum.overflow {
						current[mac] = sum.bytes
					}
				}
			}
			next.samples[key] = prev.samples[key].next(now, online, current)
		}
		h.mu.Lock()
		if h.closed || ctx.Err() != nil {
			h.mu.Unlock()
			return nil, context.Canceled
		}
		h.touchLocked()
		h.meterRates = next
		h.mu.Unlock()
		prev = next
	}
	result := make(map[string]Rate)
	for _, mac := range online {
		if rate, ok := prev.samples[scope].values[mac]; ok {
			result[mac] = rate
		}
	}
	return result, nil
}
