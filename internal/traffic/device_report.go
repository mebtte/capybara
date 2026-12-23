package traffic

import (
	"context"
	"math"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type DeviceWindow struct {
	now       time.Time
	saved     store.DeviceMeterHistory
	legacy    store.TrafficCalendar
	available bool
}

type DeviceReports struct {
	Report
	Classified       bool    `json:"classified,omitempty"`
	MeterUnavailable bool    `json:"meterUnavailable,omitempty"`
	Internet         *Report `json:"trafficInternet,omitempty"`
	LAN              *Report `json:"trafficLAN,omitempty"`
}

// 列表和详情用同一份自然日数据. 整点之间只在内存中预览, 保留已结算日期和已确认的部分用量.
func MeterWindow(ctx context.Context, src Source, db *store.Store, mac string) (*DeviceWindow, error) {
	reader, ok := src.(DeviceMeterSource)
	if !ok {
		return nil, nil
	}
	now, err := src.LocalTime(ctx)
	if err != nil {
		return nil, err
	}
	days := historyDays
	if mac == "" {
		days = 7
	}
	first := now.AddDate(0, 0, 1-days).Format(time.DateOnly)
	h, err := db.DeviceMeterHistory(ctx, first, mac)
	if err != nil || h.Started.IsZero() {
		return nil, err
	}
	if mac != "" && h.Resets[mac].Pending {
		return nil, nil
	}
	var cal store.TrafficCalendar
	if first < h.Started.Format(time.DateOnly) {
		cal, err = db.TrafficCalendar(ctx, first, mac)
		if err != nil {
			return nil, err
		}
	}
	snap, readErr := reader.DeviceMeter(ctx)
	today := now.Format(time.DateOnly)
	live := readErr == nil && snap.Epoch != "" && !now.Before(h.Observed) && today >= h.Observed.Format(time.DateOnly)
	if live {
		advanceMeter(&h, now, snap, mac)
	} else {
		h.Incomplete[today] = true
	}
	return &DeviceWindow{now: now, saved: h, legacy: cal, available: live}, nil
}

func (w *DeviceWindow) start(mac, scope string) time.Time {
	start := w.saved.Started
	if base := w.legacy.Days[w.legacy.Latest]; scope == "" && base != nil && base.Since.Before(start) {
		start = base.Since
	}
	if reset := w.saved.Resets[mac]; reset.At > start.Unix() {
		start = time.Unix(reset.At, 0).In(w.now.Location())
	}
	return start
}

// 旧自然日档案仅参与总量, 切换当天只加一次旧读数. 同网段传输在收发设备上分别计下载和上传.
func (w *DeviceWindow) usage(date, mac, scope string) (openwrt.Traffic, bool) {
	if date < w.saved.Started.Format(time.DateOnly) {
		day := w.legacy.Days[date]
		if scope == "" && day != nil && date < w.legacy.Latest && day.Complete && !day.Missing[mac] {
			return openwrt.Traffic(day.Rows[mac]), true
		}
		return openwrt.Traffic{}, false
	}
	gap, ok := w.saved.Incomplete[date]
	row := w.saved.Counts[store.MeterKey{Day: date, MAC: mac}]
	switch scope {
	case "trafficInternet":
		return openwrt.Traffic(row.Internet), ok && !gap
	case "trafficLAN":
		return openwrt.Traffic(row.LAN), ok && !gap
	}
	sum := total{bytes: openwrt.Traffic(row.Legacy)}
	sum.add(openwrt.Traffic(row.Internet))
	sum.add(openwrt.Traffic(row.LAN))
	return sum.bytes, ok && !gap && !sum.overflow
}

func (w *DeviceWindow) Reports(mac string) DeviceReports {
	report := func(scope string) *Report {
		r := dailyReport(w.now, w.start(mac, scope), true, func(date string) (openwrt.Traffic, bool) {
			return w.usage(date, mac, scope)
		})
		r.MAC = mac
		return &r
	}
	return DeviceReports{Report: *report(""), Classified: true, MeterUnavailable: !w.available, Internet: report("trafficInternet"), LAN: report("trafficLAN")}
}

// 旧归档的空间和积压告警沿用原后台检查. 自然日切换前的原生记录只在总量明细中展示.
func (h *History) DeviceDetail(ctx context.Context, src Source, window *DeviceWindow, mac string) DeviceReports {
	result := window.Reports(mac)
	reset := window.saved.Resets[mac]
	base := window.legacy.Days[window.legacy.Latest]
	first := result.Start.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	native := Report{MAC: mac, Start: cycleStart(window.now)}
	if base == nil || base.Since.Format(time.DateOnly) <= first || reset.At >= base.Since.Unix() {
		h.includeStorage(ctx, src, &native)
	} else {
		h.includeHistory(ctx, src, &native, reset)
		for _, day := range native.Daily {
			if day.Date >= first && day.Date < base.Since.Format(time.DateOnly) && day.Date < cycleDate(window.now) {
				if result.LegacyUntil == "" {
					result.LegacyUntil = day.Date
				}
				result.Daily = append(result.Daily, day)
			}
		}
	}
	result.Storage = native.Storage
	return result
}

func (w *DeviceWindow) SevenDays(rows []openwrt.Device, scope string) map[string]uint64 {
	values := make(map[string]uint64, len(rows))
	for _, row := range rows {
		mac := row.MAC
		if r := w.saved.Resets[mac]; r.Pending || r.At > w.now.Unix() {
			continue
		}
		first := w.start(mac, scope).Format(time.DateOnly)
		sum := total{}
		complete := true
		for age := 0; age <= lastAge[sevenDayPeriod]; age++ {
			date := w.now.AddDate(0, 0, -age).Format(time.DateOnly)
			if date < first {
				break
			}
			v, ok := w.usage(date, mac, scope)
			complete = complete && ok
			sum.add(v)
		}
		if !sum.overflow && sum.bytes.Upload <= math.MaxUint64-sum.bytes.Download && (complete || sum.bytes != (openwrt.Traffic{})) {
			values[mac] = sum.bytes.Upload + sum.bytes.Download
		}
	}
	return values
}
