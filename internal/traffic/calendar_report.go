package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// calendarValue 供实时查询和零点结算共用. 输入为已扣除单设备重置基准的原生计数.
// 跨越 UTC 换日时, 自然日流量 = 上个周期余量 + 新周期当前值.
func calendarValue(base *store.TrafficCalendarDay, mac string, reset store.TrafficReset, now time.Time, past DailyTraffic, live openwrt.Traffic) (openwrt.Traffic, string) {
	first, last := cycleDate(base.At), cycleDate(now)
	afterReset := reset.At >= base.At.Unix()
	if !base.Complete && !afterReset {
		return live, incomplete
	}
	if afterReset && reset.Day == last {
		return live, ready
	}
	offset := openwrt.Traffic(base.Rows[mac])
	if afterReset {
		offset = openwrt.Traffic{}
	} else if reset.Day == first {
		offset = delta(offset, reset)
	}
	part := live
	if first != last {
		if past.State == loading {
			return live, loading
		}
		if past.State != ready {
			return live, incomplete
		}
		part = past.Traffic
	}
	if part.Upload < offset.Upload || part.Download < offset.Download {
		return live, incomplete
	}
	sum := total{bytes: openwrt.Traffic{Upload: part.Upload - offset.Upload, Download: part.Download - offset.Download}}
	if first != last {
		sum.add(live)
	}
	if sum.overflow {
		return live, incomplete
	}
	return sum.bytes, ready
}

func (h *History) calendarReport(ctx context.Context, r Report, s sample, reset store.TrafficReset) (Report, error) {
	if h.Resets == nil {
		return r, nil
	}
	first := s.at.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	c, err := h.Resets.TrafficCalendar(ctx, first, r.MAC)
	if err != nil {
		return Report{}, err
	}
	if c.Latest == "" {
		return r, nil
	}
	// 与列表相同, 排除在读实时值与日统计的间隙由另一端完成重置的样本.
	current, err := h.Resets.TrafficReset(ctx, r.MAC)
	if err != nil {
		return Report{}, err
	}
	if current != reset {
		return Report{}, errCycleChanged
	}
	return calendarReport(r, c, s.at, reset, historyDays), nil
}

func calendarReport(native Report, c store.TrafficCalendar, now time.Time, reset store.TrafficReset, days int) Report {
	start := midnight(now)
	date := start.Format(time.DateOnly)
	base := c.Days[c.Latest]
	since := base.Since
	r := Report{MAC: native.MAC, Start: start, Storage: native.Storage}
	if reset.At > since.Unix() {
		since = time.Unix(reset.At, 0).In(now.Location())
	}
	if since.After(start.AddDate(0, 0, 1-historyDays)) {
		r.ResetAt = &since
	}

	// 原生周期最多涉及今天和昨天两个文件. 首次打开时等待归档异步加载.
	value, state := native.Totals[0], incomplete
	if c.Latest == date && !base.At.After(now) {
		past := DailyTraffic{State: incomplete}
		if native.States[1] == loading {
			past.State = loading
		}
		for _, day := range native.Daily {
			if day.Date == cycleDate(base.At) {
				past = day
				break
			}
		}
		value, state = calendarValue(base, r.MAC, reset, now, past, value)
	} else if reset.At >= start.Unix() && reset.Day == cycleDate(now) {
		value, state = native.Totals[0], ready
	}
	r.Daily = []DailyTraffic{{Date: date, State: state, Traffic: value}}
	r.Totals[0], r.States[0] = value, state
	sum := total{bytes: value}
	age := 1
	for period := 1; period < len(lastAge) && lastAge[period] < days; period++ {
		for ; age <= lastAge[period]; age++ {
			d := start.AddDate(0, 0, -age).Format(time.DateOnly)
			if d < since.Format(time.DateOnly) {
				break
			}
			row := DailyTraffic{Date: d, State: incomplete}
			if saved := c.Days[d]; saved != nil && d < c.Latest && saved.Complete && !saved.Missing[r.MAC] {
				row.State = ready
				row.Traffic = openwrt.Traffic(saved.Rows[r.MAC])
				sum.add(row.Traffic)
			} else {
				state = incomplete
			}
			r.Daily = append(r.Daily, row)
		}
		if sum.overflow {
			state = incomplete
		}
		r.States[period] = state
		if state == ready {
			r.Totals[period] = sum.bytes
		}
	}
	// 旧记录保留原日期和字节数, 只供查阅. 自然日各档汇总从切换或最后重置时起算.
	if days == historyDays && reset.At < base.Since.Unix() {
		cutoff := base.Since.Format(time.DateOnly)
		earliest := start.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
		for _, day := range native.Daily {
			if day.Date < cutoff && day.Date >= earliest && day.Date < cycleDate(now) {
				if r.LegacyUntil == "" {
					r.LegacyUntil = day.Date
				}
				r.Daily = append(r.Daily, day)
			}
		}
	}
	return r
}
