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

// ThreeDayTotals 为设备列表批量读取近三天的上下行合计. 缺项表示暂不可用, 已确认的零流量保留.
func (h *History) ThreeDayTotals(ctx context.Context, src Source, rows []openwrt.Device) map[string]uint64 {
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
		err = h.recentDays(ctx, src, start, a)
		if err != nil {
			h.discardMismatchedCache(err)
			return nil
		}
		// 日期和 MAC 共用一次批量查询, 保持列表和详情的自然日边界一致.
		if h.Resets != nil {
			cal, err = h.Resets.TrafficCalendar(ctx, now.AddDate(0, 0, -2).Format(time.DateOnly), "")
			if err != nil {
				return nil
			}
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
				r.Totals[0], r.Totals[1], r.States[1] = value, value, ready
			} else {
				r.Totals[0] = value
				a.fill(&r, min(lastAge[1], resetAge(start, reset)))
			}
			if cal.Latest != "" {
				r = calendarReport(r, cal, now, reset, 3)
			}
			if r.States[1] != ready {
				continue
			}
			value = r.Totals[1]
			if value.Upload <= math.MaxUint64-value.Download {
				values[mac] = value.Upload + value.Download
			}
		}
		return values
	}
	return nil
}

func (h *History) recentDays(ctx context.Context, src Source, start time.Time, a *archives) error {
	files, err := src.TrafficFiles(ctx)
	if errors.Is(err, openwrt.ErrNLBWMismatch) {
		return err
	}
	a.listFailed = err != nil
	var queue []archiveDay
	for age := 1; age <= lastAge[1]; age++ {
		day := start.AddDate(0, 0, -age).Format(time.DateOnly)
		if slices.Contains(files.Days, day) {
			queue = append(queue, archiveDay{name: day, age: age})
		}
	}
	first := start.AddDate(0, 0, -lastAge[1]).Format(time.DateOnly)
	until := start.Format(time.DateOnly)
	var saved store.TrafficArchive
	if h.Resets != nil {
		saved, err = h.Resets.TrafficArchiveRange(ctx, first, until)
		a.archiveFailed = err != nil
	}
	a.loadDays(start, queue, saved)
	for _, day := range a.queue {
		counts, err := src.TrafficDay(ctx, day.name)
		if errors.Is(err, openwrt.ErrNLBWMismatch) {
			return err
		}
		if err != nil {
			a.days[day.age].state = incomplete
		} else {
			a.merge(day, counts)
		}
		// cron 可能刚提交并移走前天的原件. 仅补读 SQLite 中的新明细, 覆盖同日原始读数.
		if h.Resets != nil && day.age >= retainedDays {
			version, err := h.Resets.TrafficArchiveVersion(ctx)
			if err != nil {
				a.archiveFailed = true
			} else if version != a.version {
				saved, err = h.Resets.TrafficArchiveRange(ctx, first, until)
				a.archiveFailed = err != nil
				a.loadDays(start, nil, saved)
			}
		}
	}
	return ctx.Err()
}
