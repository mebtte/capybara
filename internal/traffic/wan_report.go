package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// WANReport 使用路由器本地自然日. 当前接口读数只在本次请求的内存快照上续算.
func WANReport(ctx context.Context, db *store.Store, now time.Time, wan openwrt.Interface) (Report, error) {
	o, err := openwrt.WANStatusObservation(now, wan)
	if err != nil {
		o.At = now
	}
	return reportWAN(ctx, db, o)
}

func reportWAN(ctx context.Context, db *store.Store, o openwrt.WANObservation) (Report, error) {
	h, err := db.WANHistory(ctx)
	if err != nil {
		return Report{}, err
	}
	now := o.At
	today := now.Format(time.DateOnly)
	if h.Base.Observed.IsZero() {
		return dailyReport(now, time.Time{}, false, nil), nil
	}
	last := h.Base.Observed.Format(time.DateOnly)
	if o.BootID == "" || today < last {
		// 在线计数暂不可读时保留已结算的历史. 下一次读数可从原基准继续.
		markInterfaceGap(h.Daily, today)
		markInterfaceGap(h.Daily, last)
	} else if now.After(h.Base.Observed) {
		advanceInterface(&h.Base, h.Daily, o)
	}
	return dailyReport(now, h.Base.Started, false, func(date string) (openwrt.Traffic, bool) {
		day, ok := h.Daily[date]
		return openwrt.Traffic(day.TrafficCounts), ok && !day.Incomplete
	}), nil
}
