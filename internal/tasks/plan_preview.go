package tasks

import (
	"math/bits"
	"time"
)

const minutesPerDay = 24 * 60

// Preview 合并所有计划, 每次命中后从下一分钟开始, 确保同一分钟只出现一次.
func Preview(plans []Plan, now time.Time) ([]int64, error) {
	rules, err := compilePlans(plans)
	if err != nil {
		return nil, err
	}
	result := make([]int64, 0, 3)
	if len(rules) == 0 {
		return result, nil
	}
	cursor := now.Truncate(time.Minute).Add(time.Minute)
	// 搜索一个公历周期, 覆盖跨世纪的闰日, 同时为时区跳变造成的缺失日期设定上界.
	for len(result) < 3 && cursor.Year()-now.Year() <= 400 {
		from := cursor.Hour()*60 + cursor.Minute()
		at := minutesPerDay
		for _, rule := range rules {
			if rule.matchesDate(cursor) {
				at = min(at, rule.nextMinute(from))
			}
		}
		next := cursor.Add(time.Duration(at-from) * time.Minute)
		// 只在固定 UTC 偏移内按墙上时间前进. 遇到夏令时切换时从新偏移的
		// 第一分钟重新查找, 自动跳过缺失时间, 分别显示回拨前后的两次运行.
		if _, change := cursor.ZoneBounds(); change.After(cursor) && !change.After(next) {
			cursor = change.Add(time.Minute - time.Nanosecond).Truncate(time.Minute)
			continue
		}
		cursor = next
		if at < minutesPerDay {
			result = append(result, next.Unix())
			cursor = cursor.Add(time.Minute)
		}
	}
	return result, nil
}

func (s schedule) matchesDate(t time.Time) bool {
	return s.months&(1<<t.Month()) != 0 &&
		(s.days&(1<<t.Day()) != 0 || s.weekdays&(1<<t.Weekday()) != 0)
}

// 返回今天从 from 起第一个有效分钟, 当天已无可用时间时跳到次日零点.
func (s schedule) nextMinute(from int) int {
	h, m := from/60, from%60
	for ; h < 24; h++ {
		if s.hours&(1<<h) != 0 && s.minutes>>m != 0 {
			return h*60 + m + bits.TrailingZeros64(s.minutes>>m)
		}
		m = 0
	}
	return minutesPerDay
}
