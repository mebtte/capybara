package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type WiFiUsage struct {
	Traffic         map[string]Report `json:"traffic,omitempty"`
	TrafficInternet map[string]Report `json:"trafficInternet,omitempty"`
	TrafficLAN      map[string]Report `json:"trafficLAN,omitempty"`
}

// WiFiReports 在同一快照中读取三组历史, 在内存中续算到列表的采样时刻.
func WiFiReports(ctx context.Context, db *store.Store, now time.Time, cfg openwrt.WiFiConfig) (WiFiUsage, error) {
	histories, err := db.WiFiHistory(ctx)
	if err != nil {
		return WiFiUsage{}, err
	}
	r := WiFiUsage{make(map[string]Report), make(map[string]Report), make(map[string]Report)}
	for _, n := range cfg.Networks {
		sample := cfg.Traffic[n.ID]
		if sample.Key == "" {
			continue
		}
		raw := histories[sample.Key]
		internet := histories[wifiInternetKey+sample.Key]
		lan := histories[wifiLANKey+sample.Key]
		previewWiFi(raw, now, n, sample.Bands)
		previewWiFi(internet, now, n, sample.Internet)
		previewWiFi(lan, now, n, sample.LAN)
		if internet != nil || len(sample.Internet) != 0 {
			r.TrafficInternet[n.ID] = wifiDaily(now, internet)
		}
		if lan != nil || len(sample.LAN) != 0 {
			r.TrafficLAN[n.ID] = wifiDaily(now, lan)
		}
		preferWiFiBreakdown(raw, internet, lan)
		r.Traffic[n.ID] = wifiDaily(now, raw)
	}
	return r, nil
}

func wifiDaily(now time.Time, h *store.WiFiHistory) Report {
	if h == nil {
		return dailyReport(now, time.Time{}, true, nil)
	}
	return dailyReport(now, h.Started, true, func(date string) (openwrt.Traffic, bool) {
		day, ok := h.Daily[date]
		return openwrt.Traffic(day.TrafficCounts), ok && !day.Incomplete
	})
}

// 接口和 nft 计数的帧长度可能不同. 同一日两类覆盖完整时, 总量取同一组计数的和.
// 升级前和分类中途启用的日期保留原接口总量, 原始基准始终独立续算.
func preferWiFiBreakdown(raw, internet, lan *store.WiFiHistory) {
	if raw == nil || internet == nil || lan == nil {
		return
	}
	start := internet.Started
	if lan.Started.After(start) {
		start = lan.Started
	}
	first := start.Format(time.DateOnly)
	for date, pub := range internet.Daily {
		local, ok := lan.Daily[date]
		if !ok || pub.Incomplete || local.Incomplete || date == first && start.After(raw.Started) {
			continue
		}
		sum := total{bytes: openwrt.Traffic(pub.TrafficCounts)}
		sum.add(openwrt.Traffic(local.TrafficCounts))
		if !sum.overflow {
			raw.Daily[date] = store.WANDay{TrafficCounts: store.TrafficCounts(sum.bytes)}
		}
	}
}

func previewWiFi(h *store.WiFiHistory, now time.Time, n openwrt.WiFiNetwork, bands map[string]openwrt.WANObservation) {
	if h == nil || h.Started.IsZero() {
		return
	}
	today := now.Format(time.DateOnly)
	if now.Before(h.Observed) || today < h.Observed.Format(time.DateOnly) {
		markInterfaceGap(h.Daily, today)
	} else {
		advanceWiFi(h, now, n, bands, false)
	}
	// 单个频段暂时不可用时, 保留其他频段及该热点此前已确认的部分.
	if !n.Disabled {
		for _, radio := range [...]string{n.Radio, n.Secondary} {
			if _, ok := bands[radio]; radio != "" && !ok {
				markInterfaceGap(h.Daily, today)
			}
		}
	}
}
