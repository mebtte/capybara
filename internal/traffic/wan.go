package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// CaptureWAN 由整点任务和启停流程调用. 先读系统再取得写锁, 避免接口查询阻塞其它配置写入.
func CaptureWAN(ctx context.Context, src *openwrt.Client, db *store.Store) error {
	o, err := src.WANObservation(ctx)
	if err != nil {
		return err
	}
	return captureWAN(ctx, db, o)
}

func captureWAN(ctx context.Context, db *store.Store, o openwrt.WANObservation) error {
	oldest := o.At.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	return db.UpdateWAN(ctx, oldest, func(h *store.WANHistory) bool {
		// 路由器启动后可能尚未校时. 同时核对绝对时刻和路由器日期,
		// 保护已经结算的日期及最近基准, 等待时钟追上后再续算.
		if !o.At.After(h.Base.Observed) || o.At.Format(time.DateOnly) < h.Base.Observed.Format(time.DateOnly) {
			return false
		}
		advanceInterface(&h.Base, h.Daily, o)
		return true
	})
}

// 同一内核接口在断线期间保留原基准. 改名后仍按 ifindex 续算,
// 切到其它已有设备时从新基准开始, 避免重复计入曾经使用过的接口流量.
func interfaceIncrement(b *store.WANBaseline, o openwrt.WANObservation) openwrt.Traffic {
	if b.BootID != o.BootID {
		b.BootID, b.Device, b.IfIndex = o.BootID, "", 0
		b.TrafficCounts = store.TrafficCounts{}
	}
	if !o.Up {
		return openwrt.Traffic{}
	}
	var add openwrt.Traffic
	switch {
	case b.Observed.IsZero():
		// 首次采样时, 接口已有计数属于统计起点之前.
	case b.IfIndex == 0:
		add = o.Traffic
	case b.IfIndex == o.IfIndex:
		// 内核计数可能单向回退, 两个方向分别处理.
		add = o.Traffic
		if add.Upload >= b.Upload {
			add.Upload -= b.Upload
		}
		if add.Download >= b.Download {
			add.Download -= b.Download
		}
	case b.Device == o.Device && o.IfIndex > b.IfIndex:
		// 同名接口重新创建, 例如 PPPoE 重新拨号.
		add = o.Traffic
	}
	b.Device, b.IfIndex, b.TrafficCounts = o.Device, o.IfIndex, store.TrafficCounts(o.Traffic)
	return add
}

// WAN 和 WiFi 接口共用日结算和预览规则. 零点任务在 00:00 这一分钟采到的最后一段差值归前一日.
// 跨过零点后无法按自然日拆分的增量留空, 明确标记受影响日期.
func advanceInterface(b *store.WANBaseline, daily map[string]store.WANDay, o openwrt.WANObservation) {
	today := o.At.Format(time.DateOnly)
	previous := b.Observed.Format(time.DateOnly)
	target := today
	add := interfaceIncrement(b, o)
	if b.Observed.IsZero() {
		b.Started = o.At
	} else if previous != today {
		midnight := o.At.Hour() == 0 && o.At.Minute() == 0
		if midnight && previous == o.At.AddDate(0, 0, -1).Format(time.DateOnly) {
			target = previous
		} else {
			markInterfaceGap(daily, previous)
			if !midnight {
				markInterfaceGap(daily, today)
			}
			add = openwrt.Traffic{}
		}
	}
	b.Observed = o.At
	day := daily[target]
	sum := total{bytes: openwrt.Traffic(day.TrafficCounts)}
	sum.add(add)
	day.TrafficCounts = store.TrafficCounts(sum.bytes)
	day.Incomplete = day.Incomplete || sum.overflow
	daily[target] = day
	if _, ok := daily[today]; !ok {
		daily[today] = store.WANDay{}
	}
}

func markInterfaceGap(daily map[string]store.WANDay, date string) {
	day := daily[date]
	day.Incomplete = true
	daily[date] = day
}
