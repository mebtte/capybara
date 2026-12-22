package traffic

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 列表沿用详情的近 7 天档位, 日期边界和汇总值都按同一档读取.
const sevenDayPeriod = 2

// SevenDayTotals 为设备列表批量读取近七天的上下行合计. 缺项表示暂不可用, 已确认的零流量保留.
func (h *History) SevenDayTotals(ctx context.Context, src Source, rows []openwrt.Device) map[string]uint64 {
	if len(rows) == 0 || ctx.Err() != nil {
		return nil
	}
	daily, err := src.TrafficDaily(ctx)
	if err != nil || !daily {
		h.discardMismatchedCache(err)
		return nil
	}
	// 当天只采样一次. 查询期间换日或切换归档日期时, 按新周期重读整批数据.
	for range 2 {
		now, err := src.LocalTime(ctx)
		if err != nil || ctx.Err() != nil {
			return nil
		}
		var cal store.TrafficCalendar
		var resets map[string]store.TrafficReset
		if h.Resets != nil {
			resets, err = h.Resets.TrafficResets(ctx)
			if err != nil {
				return nil
			}
		}
		sampledAt := time.Now()
		current, err := src.TrafficDay(ctx, "")
		if err != nil {
			h.discardMismatchedCache(err)
			return nil
		}
		start := cycleStart(now)
		a := &archives{listed: true, resets: resets}
		maxAge := lastAge[sevenDayPeriod]
		// 日期和 MAC 共用一次批量查询, 保持列表和详情的自然日边界一致.
		if h.Resets != nil {
			cal, err = h.Resets.TrafficCalendar(ctx, now.AddDate(0, 0, -maxAge).Format(time.DateOnly), "")
			if err != nil {
				return nil
			}
			// 自然日历史已在日统计中, 仅需上个原生周期补齐今天跨 UTC 零点的流量.
			if cal.Latest != "" {
				maxAge = 1
			}
		}
		if err := h.recentDays(ctx, src, start, a, maxAge); err != nil {
			h.discardMismatchedCache(err)
			return nil
		}
		// 另一端可能刚重置某台设备, 跳过基准发生变化的设备并保留其他读数.
		if h.Resets != nil {
			resets, err = h.Resets.TrafficResets(ctx)
			if err != nil {
				return nil
			}
		}
		if err := (sample{at: now}).verifyCycle(ctx, src, nil); errors.Is(err, errCycleChanged) {
			continue
		} else if err != nil {
			return nil
		}
		h.seedRates(sampledAt, rows, current)
		values := make(map[string]uint64, len(rows))
		for _, row := range rows {
			mac := openwrt.DeviceMAC(row.MAC)
			reset := a.resets[mac]
			// 列表只读. 待重置设备由详情页核验首次有效采样并完成落盘.
			if mac == "" || reset.Pending || reset.At > now.Unix() || reset != resets[mac] {
				continue
			}
			value := current[mac]
			r := Report{MAC: mac, Start: start}
			if reset.At != 0 && reset.At >= start.Unix() {
				value = delta(value, reset)
				r.Totals[0], r.Totals[sevenDayPeriod], r.States[sevenDayPeriod] = value, value, ready
			} else {
				r.Totals[0] = value
				a.fill(&r, min(maxAge, resetAge(start, reset)))
			}
			if cal.Latest != "" {
				r = calendarReport(r, cal, now, reset, lastAge[sevenDayPeriod]+1)
			}
			if r.States[sevenDayPeriod] != ready {
				continue
			}
			value = r.Totals[sevenDayPeriod]
			if value.Upload <= math.MaxUint64-value.Download {
				values[mac] = value.Upload + value.Download
			}
		}
		return values
	}
	return nil
}

func (h *History) recentDays(ctx context.Context, src Source, start time.Time, a *archives, maxAge int) error {
	files, err := src.TrafficFiles(ctx)
	if errors.Is(err, openwrt.ErrNLBWMismatch) {
		return err
	}
	a.listFailed = err != nil
	var queue []archiveDay
	for age := 1; age <= maxAge; age++ {
		day := start.AddDate(0, 0, -age).Format(time.DateOnly)
		if slices.Contains(files.Days, day) {
			queue = append(queue, archiveDay{name: day, age: age})
		}
	}
	first := start.AddDate(0, 0, -maxAge).Format(time.DateOnly)
	until := start.Format(time.DateOnly)
	var saved store.TrafficArchive
	if h.Resets != nil {
		saved, err = h.Resets.TrafficArchiveRange(ctx, first, until)
		a.archiveFailed = err != nil
	}
	a.loadDays(start, queue, saved)
	checkArchive := false
	for _, day := range a.queue {
		checkArchive = checkArchive || day.age >= retainedDays
		counts, err := src.TrafficDay(ctx, day.name)
		if errors.Is(err, openwrt.ErrNLBWMismatch) {
			return err
		}
		if err != nil {
			a.days[day.age].state = incomplete
		} else {
			a.merge(day, counts)
		}
	}
	// cron 可能一次归档多日并移走原件. 读完整批后统一核对版本, 以已归档的日值为准.
	if h.Resets != nil && checkArchive {
		version, err := h.Resets.TrafficArchiveVersion(ctx)
		if err != nil {
			a.archiveFailed = true
		} else if version != a.version {
			saved, err = h.Resets.TrafficArchiveRange(ctx, first, until)
			a.archiveFailed = err != nil
			a.loadDays(start, nil, saved)
		}
	}
	return ctx.Err()
}
