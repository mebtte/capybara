package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 切换日仅将旧服务已经确认的自然日增量加入总量. 两类新计数从同一份内核基准起算.
func legacyDeviceUsage(ctx context.Context, src Source, db *store.Store, now time.Time) map[string]store.TrafficCounts {
	cal, err := db.TrafficCalendar(ctx, "", "")
	if err != nil || cal.Latest != now.Format(time.DateOnly) {
		return nil
	}
	prev := cal.Days[cal.Latest]
	if !prev.Complete || prev.At.After(now) {
		return nil
	}
	if daily, err := src.TrafficDaily(ctx); err != nil || !daily {
		return nil
	}
	live, err := src.TrafficDay(ctx, "")
	if err != nil {
		return nil
	}
	var past map[string]openwrt.Traffic
	if cycleDate(prev.At) != cycleDate(now) {
		past, err = src.TrafficDay(ctx, cycleDate(prev.At))
		if err != nil {
			return nil
		}
	}
	if (sample{at: now}).verifyCycle(ctx, src, nil) != nil {
		return nil
	}
	resets, err := db.TrafficResets(ctx)
	if err != nil {
		return nil
	}
	return calendarIncrements(prev, now, past, live, resets, now.Unix()+1).Rows
}
