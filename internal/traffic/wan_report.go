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
	r := Report{Start: midnight(now)}
	if h.Base.Observed.IsZero() {
		r.States = [5]string{loading, loading, loading, loading, loading}
		r.Daily = []DailyTraffic{{Date: today, State: loading}}
		return r, nil
	}
	last := h.Base.Observed.Format(time.DateOnly)
	if o.BootID == "" || today < last {
		// 在线计数暂不可读时保留已结算的历史. 下一次读数可从原基准继续.
		markWANGap(&h, today)
		markWANGap(&h, last)
	} else if now.After(h.Base.Observed) {
		advanceWAN(&h, o)
	}
	first := h.Base.Started.Format(time.DateOnly)
	if first >= now.AddDate(0, 0, 1-historyDays).Format(time.DateOnly) && first <= today {
		r.ResetAt = &h.Base.Started
	}
	// 各窗口按日历日期倒推, 跨月和夏令时切换时始终包含当天.
	state := ready
	sum := total{}
	for i, end := range lastAge {
		for age := len(r.Daily); age <= end; age++ {
			date := r.Start.AddDate(0, 0, -age).Format(time.DateOnly)
			if age > 0 && date < first {
				break
			}
			day, ok := h.Daily[date]
			row := DailyTraffic{Date: date, State: incomplete}
			if ok && !day.Incomplete {
				row.State, row.Traffic = ready, openwrt.Traffic(day.TrafficCounts)
				sum.add(row.Traffic)
			} else {
				state = incomplete
			}
			r.Daily = append(r.Daily, row)
		}
		if sum.overflow {
			state = incomplete
		}
		r.States[i] = state
		if state == ready {
			r.Totals[i] = sum.bytes
		}
	}
	return r, nil
}
