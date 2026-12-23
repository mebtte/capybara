package traffic

import (
	"context"
	"errors"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func midnight(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

func cycleDate(now time.Time) string { return cycleStart(now).Format(time.DateOnly) }

// CaptureDevices 在路由器本地零点保存所有设备的同一份分界读数. 其他整点仅补漏或初始化.
// 原生周期依旧以 UTC 零点为界, 设备重置与历史文件校验都使用原生周期.
func CaptureDevices(ctx context.Context, src Source, db *store.Store) error {
	now, err := src.LocalTime(ctx)
	if err != nil {
		return err
	}
	date := now.Format(time.DateOnly)
	latest, err := db.LatestTrafficCalendar(ctx)
	if err != nil || latest == date {
		return err
	}
	if latest > date {
		return store.ErrTrafficArchiveConflict
	}
	daily, err := src.TrafficDaily(ctx)
	if err != nil {
		return err
	}
	if !daily {
		return ErrNotDaily
	}
	rows, err := src.TrafficDay(ctx, "")
	if err != nil {
		return err
	}
	if rows == nil {
		return ErrArchiveRead
	}
	if err = (sample{at: now}).verifyCycle(ctx, src, nil); err != nil {
		return err
	}
	// 确保采样时的原始计数可跨重启恢复. 与设备重置共用 nlbwmon 的持久化目录.
	if saver, ok := src.(interface{ SaveTrafficForUpgrade(context.Context) error }); ok {
		if err = saver.SaveTrafficForUpgrade(ctx); err != nil {
			return err
		}
	}
	calendar, err := db.TrafficCalendar(ctx, "", "")
	if err != nil || calendar.Latest == date {
		return err
	}
	prev := calendar.Days[calendar.Latest]
	boundary := midnight(now)
	onTime := now.Sub(boundary) < time.Minute
	next := store.TrafficCalendarDay{At: now, Since: now, Complete: prev == nil || onTime, Rows: map[string]store.TrafficCounts{}}
	if onTime {
		next.Since = boundary
	}
	if prev != nil {
		next.Since = prev.Since
	}
	// 当两个换日时刻重合, 新周期的读数全部属于新一天.
	aligned := onTime && boundary.Equal(cycleStart(now))
	if !aligned {
		for mac, v := range rows {
			next.Rows[mac] = store.TrafficCounts(v)
		}
	} else {
		rows = nil
	}

	var past map[string]openwrt.Traffic
	var pastErr error
	consecutive := prev != nil && prev.At.AddDate(0, 0, 1).Format(time.DateOnly) == date && onTime
	if consecutive && cycleDate(prev.At) != cycleDate(now) {
		// 原生周期也在零点切换时, 上一份文件可能还在写入. 复用已获取的零点读数重试.
		past, pastErr = readClosingCycle(ctx, src, cycleDate(prev.At))
	}
	// 上一日缺档仍需及时保存新分界, 让下一日能够恢复正常.
	err = db.AdvanceTrafficCalendar(ctx, calendar.Latest, next, func(resets map[string]store.TrafficReset) store.TrafficCalendarDay {
		if !consecutive || !prev.Complete || pastErr != nil {
			return store.TrafficCalendarDay{}
		}
		return closeCalendarDay(prev, now, past, rows, resets)
	})
	return errors.Join(err, pastErr)
}

func readClosingCycle(ctx context.Context, src Source, date string) (map[string]openwrt.Traffic, error) {
	rows, err := src.TrafficDay(ctx, date)
	if err != nil || rows == nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
			rows, err = src.TrafficDay(ctx, date)
		}
	}
	if rows == nil && err == nil {
		err = ErrArchiveRead
	}
	return rows, err
}

// 先按原生周期扣掉用户重置前的计数, 再统一按自然日分段. 未出现的设备占用零行.
func closeCalendarDay(prev *store.TrafficCalendarDay, now time.Time, past, current map[string]openwrt.Traffic, resets map[string]store.TrafficReset) store.TrafficCalendarDay {
	return calendarIncrements(prev, now, past, current, resets, midnight(now).Unix())
}

func calendarIncrements(prev *store.TrafficCalendarDay, now time.Time, past, current map[string]openwrt.Traffic, resets map[string]store.TrafficReset, end int64) store.TrafficCalendarDay {
	closed := store.TrafficCalendarDay{Complete: true, Rows: make(map[string]store.TrafficCounts), Missing: make(map[string]bool)}
	first, last := cycleDate(prev.At), cycleDate(now)

	add := func(mac string) {
		reset := resets[mac]
		if reset.Pending || reset.At >= end {
			return
		}
		startValue, endValue := past[mac], current[mac]
		if reset.Day == first {
			startValue = delta(startValue, reset)
		}
		if reset.Day == last {
			endValue = delta(endValue, reset)
		}
		value, state := calendarValue(prev, mac, reset, now, DailyTraffic{State: ready, Traffic: startValue}, endValue)
		if state != ready {
			closed.Missing[mac] = true
		} else if value != (openwrt.Traffic{}) {
			closed.Rows[mac] = store.TrafficCounts(value)
		}
	}
	for mac := range past {
		add(mac)
	}
	for mac := range current {
		if _, ok := past[mac]; !ok {
			add(mac)
		}
	}
	// 原始读数中整行消失时仍须检查旧的非零分界, 仅将受影响的设备标为缺档.
	for mac := range prev.Rows {
		_, archived := past[mac]
		_, live := current[mac]
		if !archived && !live {
			add(mac)
		}
	}
	return closed
}
