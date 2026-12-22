package traffic

import (
	"math"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const (
	ready       = "ready"
	loading     = "loading"
	incomplete  = "incomplete"
	unavailable = "unavailable"
	historyDays = 90
)

// 统计窗口的最大日龄, 当天为 0. 按归档的日期而非本地经过的小时数划分窗口.
var lastAge = [...]int{0, 2, 6, 29, historyDays - 1}

func cycleStart(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour).In(now.Location())
}

type archiveDay struct {
	name string
	age  int
}

type total struct {
	bytes    openwrt.Traffic
	overflow bool
}

// 以相对日龄索引同一周期的快照, 所有设备共用一份逐日计数.
type daySnapshot struct {
	date, state string
	rows        map[string]store.TrafficCounts
}

type archives struct {
	cycle                        string
	expires, nextTry             time.Time
	listed, listFailed, retrying bool
	archiveFailed                bool
	version                      string
	resets                       map[string]store.TrafficReset
	days                         [historyDays]daySnapshot
	queue, failed                []archiveDay
}

func resetAge(start time.Time, reset store.TrafficReset) int {
	if reset.At == 0 {
		return math.MaxInt
	}
	// 重置时的文件日期由存储层校验, 切换时区后仍按原始日期统计.
	date, _ := time.Parse(time.DateOnly, reset.Day)
	return ageOf(start, date)
}

func ageOf(start, date time.Time) int {
	today := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	return int(today.Sub(date) / (24 * time.Hour))
}

func delta(row openwrt.Traffic, base store.TrafficReset) openwrt.Traffic {
	// 分方向扣除重置前的流量, 设备暂时缺失或计数回退时下限为零.
	row.Upload -= min(row.Upload, base.Upload)
	row.Download -= min(row.Download, base.Download)
	return row
}

func orderedDays(start time.Time, days []string) []archiveDay {
	var queue []archiveDay
	for _, name := range days {
		date, err := time.Parse(time.DateOnly, name)
		if age := ageOf(start, date); err == nil && age > 0 {
			queue = append(queue, archiveDay{name, age})
		}
	}
	slices.SortFunc(queue, func(a, b archiveDay) int { return a.age - b.age })
	return slices.Compact(queue)
}

func (t *total) add(row openwrt.Traffic) {
	if row.Upload > math.MaxUint64-t.bytes.Upload || row.Download > math.MaxUint64-t.bytes.Download {
		t.overflow = true
		return
	}
	t.bytes.Upload += row.Upload
	t.bytes.Download += row.Download
}

// 同一天只使用一个来源. 已提交到 SQLite 的日期优先于待清理的原件.
func (a *archives) loadDays(start time.Time, queue []archiveDay, saved store.TrafficArchive) {
	a.version = saved.Version
	for _, day := range queue {
		_, done := saved.Days[day.name]
		if day.age >= historyDays || done || (a.archiveFailed && day.age >= retainedDays) {
			continue
		}
		a.queue = append(a.queue, day)
		a.days[day.age] = daySnapshot{date: day.name, state: loading}
	}
	for name := range saved.Days {
		date, _ := time.Parse(time.DateOnly, name)
		age := ageOf(start, date)
		if age <= 0 || age >= historyDays {
			continue
		}
		// 旧版累计无法按日拆分. 有原件时由下一轮 cron 核验并补录.
		state := ready
		if saved.Daily[name] == nil {
			state = unavailable
		}
		a.days[age] = daySnapshot{name, state, saved.Daily[name]}
	}
}

// 仅原始文件需要扣除基准. SQLite 日统计在提交时已经按设备完成扣减.
func (a *archives) merge(day archiveDay, rows map[string]openwrt.Traffic) {
	counts := make(map[string]store.TrafficCounts, len(rows))
	for mac, row := range rows {
		reset := a.resets[mac]
		if day.name < reset.Day {
			continue
		}
		if day.name == reset.Day {
			row = delta(row, reset)
		}
		if row != (openwrt.Traffic{}) {
			counts[mac] = store.TrafficCounts(row)
		}
	}
	a.days[day.age] = daySnapshot{day.name, ready, counts}
}

// 顺序遍历最多 89 个历史日期, 在各档边界保存当前和. 损坏或未读的日期只影响覆盖它的窗口.
func (a *archives) fill(r *Report, maxAge int) {
	state := ready
	if a.listFailed {
		state = incomplete
	} else if !a.listed {
		state = loading
	}
	sum := total{bytes: r.Totals[0]}
	age := 1
	for period := 1; period < len(lastAge); period++ {
		for ; age <= min(lastAge[period], maxAge); age++ {
			if a.archiveFailed && age >= retainedDays {
				state = incomplete
			}
			day := a.days[age]
			if day.date == "" {
				continue
			}
			value := openwrt.Traffic(day.rows[r.MAC])
			r.Daily = append(r.Daily, DailyTraffic{Date: day.date, State: day.state, Traffic: value})
			switch day.state {
			case ready:
				sum.add(value)
			case loading:
				if state == ready {
					state = loading
				}
			default:
				state = incomplete
			}
		}
		if sum.overflow {
			state = incomplete
		}
		r.States[period] = state
		if state == ready {
			r.Totals[period] = sum.bytes
		}
	}
}
