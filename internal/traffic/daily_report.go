package traffic

import (
	"time"

	"capybara/internal/openwrt"
)

// WAN, WiFi 和代理统计共用本地日期窗口. WiFi 和代理在记录缺失时仍展示可核实的部分,
// 完整性由每日和汇总窗口各自的状态表示.
func dailyReport(now, started time.Time, includePartial bool, lookup func(string) (openwrt.Traffic, bool)) Report {
	today := now.Format(time.DateOnly)
	r := Report{Start: midnight(now)}
	if started.IsZero() {
		r.States = [5]string{loading, loading, loading, loading, loading}
		r.Daily = []DailyTraffic{{Date: today, State: loading}}
		return r
	}
	first := started.Format(time.DateOnly)
	if first >= now.AddDate(0, 0, 1-historyDays).Format(time.DateOnly) && first <= today {
		r.ResetAt = &started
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
			day, ok := lookup(date)
			row := DailyTraffic{Date: date, State: incomplete}
			if ok {
				row.State = ready
			} else {
				state = incomplete
			}
			if ok || includePartial {
				row.Traffic = day
				sum.add(day)
			}
			r.Daily = append(r.Daily, row)
		}
		if sum.overflow {
			state = incomplete
		}
		r.States[i] = state
		if state == ready || includePartial {
			r.Totals[i] = sum.bytes
		}
	}
	return r
}
