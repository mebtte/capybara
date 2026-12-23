package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type DeviceMeterSource interface {
	DeviceMeter(context.Context) (openwrt.DeviceMeter, error)
}

// SampleDeviceMeter 使用路由器本地时间. 首次切换时把可确认的当日旧值单独保存为未分类用量.
func SampleDeviceMeter(ctx context.Context, src Source, db *store.Store) error {
	reader, ok := src.(DeviceMeterSource)
	if !ok {
		return nil
	}
	active, err := db.HasDeviceMeter(ctx)
	if err != nil {
		return err
	}
	now, err := src.LocalTime(ctx)
	if err != nil {
		return err
	}
	var legacy map[string]store.TrafficCounts
	if !active {
		legacy = legacyDeviceUsage(ctx, src, db, now)
	}
	snap, err := reader.DeviceMeter(ctx)
	if err != nil || snap.Epoch == "" {
		// 缺少 netdev 支持时保留原有设备统计服务.
		return nil
	}
	return saveMeter(ctx, db, now, snap, "", store.TrafficReset{}, legacy)
}

func saveMeter(ctx context.Context, db *store.Store, now time.Time, snap openwrt.DeviceMeter, mac string, reset store.TrafficReset, legacy map[string]store.TrafficCounts) error {
	oldest := now.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	return db.UpdateDeviceMeter(ctx, oldest, mac, reset, func(h *store.DeviceMeterHistory) bool {
		if now.Before(h.Observed) || now.Equal(h.Observed) && mac == "" || now.Format(time.DateOnly) < h.Observed.Format(time.DateOnly) {
			return false
		}
		if h.Started.IsZero() {
			for address, row := range legacy {
				k := store.MeterKey{Day: now.Format(time.DateOnly), MAC: address}
				h.Counts[k] = store.MeterCounts{Legacy: row}
			}
		}
		advanceMeter(h, now, snap, "")
		return true
	})
}

// 仅结算最后一次成功采样以来的增量. 过期集合元素重新出现时从零开始, 重建整表时标出可能丢失的尾段.
func advanceMeter(h *store.DeviceMeterHistory, now time.Time, snap openwrt.DeviceMeter, only string) {
	today, prev := now.Format(time.DateOnly), h.Observed.Format(time.DateOnly)
	target := today
	first := h.Started.IsZero()
	if first {
		h.Started = now
		target = ""
	} else if prev != today {
		onTime := now.Hour() == 0 && now.Minute() == 0
		if onTime && prev == now.AddDate(0, 0, -1).Format(time.DateOnly) {
			target = prev
		} else {
			h.Incomplete[prev] = true
			h.Incomplete[today] = !onTime
			target = ""
		}
	}
	if _, ok := h.Incomplete[today]; !ok {
		h.Incomplete[today] = false
	}
	changed := !first && h.Epoch != snap.Epoch
	if changed {
		h.Incomplete[prev] = true
		h.Incomplete[today] = true
	}
	h.Observed, h.Epoch = now, snap.Epoch
	for k := range h.Counts {
		if k.Day != "" {
			continue
		}
		if _, ok := snap.Rows[k.MAC]; !ok || changed {
			delete(h.Counts, k)
		}
	}
	for mac, v := range snap.Rows {
		if only != "" && mac != only {
			continue
		}
		key := store.MeterKey{MAC: mac}
		old := h.Counts[key]
		cur := store.MeterCounts{Internet: store.TrafficCounts(v.Internet), LAN: store.TrafficCounts(v.LAN)}
		h.Counts[key] = cur
		if target == "" || cur == old {
			continue
		}
		key.Day = target
		day := h.Counts[key]
		add := func(before, next, usage store.TrafficCounts) store.TrafficCounts {
			diff := func(a, b uint64) uint64 {
				if b >= a {
					return b - a
				}
				// 空闲 48 小时后内核会清除该方向的元素. 重新出现时只计新读数.
				if b > 0 {
					h.Incomplete[target] = true
				}
				return b
			}
			sum := total{bytes: openwrt.Traffic(usage)}
			sum.add(openwrt.Traffic{Upload: diff(before.Upload, next.Upload), Download: diff(before.Download, next.Download)})
			if sum.overflow {
				h.Incomplete[target] = true
			}
			return store.TrafficCounts(sum.bytes)
		}
		day.Internet = add(old.Internet, cur.Internet, day.Internet)
		day.LAN = add(old.LAN, cur.LAN, day.LAN)
		h.Counts[key] = day
	}
}

// 用户重置与定时采样共用结算事务. 清除目标设备日值, 保留刚读取的绝对计数作为新起点.
func (h *History) ResetMeter(ctx context.Context, src Source, db *store.Store, mac string) (bool, error) {
	reader, ok := src.(DeviceMeterSource)
	if !ok {
		return false, nil
	}
	active, err := db.HasDeviceMeter(ctx)
	if err != nil || !active {
		return false, err
	}
	h.resetMu.Lock()
	defer h.resetMu.Unlock()
	now, err := src.LocalTime(ctx)
	if err != nil {
		return true, err
	}
	reset := (sample{at: now}).baseline()
	// 同时记录旧服务基准, 便于程序回退后继续使用原归档.
	if daily, _ := src.TrafficDaily(ctx); daily {
		s, err := h.sample(ctx, src, mac, true, 0)
		if err != nil {
			return true, err
		}
		reset = s.baseline()
		now = s.at
	}
	snap, err := reader.DeviceMeter(ctx)
	if err != nil {
		return true, err
	}
	if snap.Epoch == "" {
		return true, ErrResetCheckpoint
	}
	if err := saveMeter(ctx, db, now, snap, mac, reset, nil); err != nil {
		return true, ErrResetStorage
	}
	return true, nil
}
