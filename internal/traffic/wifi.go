package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type wifiSource interface {
	WiFiTraffic(context.Context) (openwrt.WiFiConfig, error)
	LocalTime(context.Context) (time.Time, error)
}

// SampleWiFi 供启动, 整点任务和无线重载前调用. 所有频段共用一次系统快照和路由器时间.
func SampleWiFi(ctx context.Context, src wifiSource, db *store.Store) error {
	cfg, err := src.WiFiTraffic(ctx)
	if err != nil {
		return err
	}
	now, err := src.LocalTime(ctx)
	if err != nil {
		return err
	}
	return captureWiFi(ctx, db, now, cfg, false)
}

// CaptureWiFiChange 复用无线写入后的回读, 区分启用中的新接口和首次接管的已有接口.
func CaptureWiFiChange(ctx context.Context, db *store.Store, now time.Time, cfg openwrt.WiFiConfig) error {
	return captureWiFi(ctx, db, now, cfg, true)
}

// 持锁后核对每个热点的最近采样时间. 持久标识与当前列表的 UCI 段名分开,
// 使双频热点更换主频段和修改名称后仍能续算.
func captureWiFi(ctx context.Context, db *store.Store, now time.Time, cfg openwrt.WiFiConfig, changed bool) error {
	oldest := now.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	return db.UpdateWiFiTraffic(ctx, oldest, func(histories map[string]*store.WiFiHistory) bool {
		for _, n := range cfg.Networks {
			sample := cfg.Traffic[n.ID]
			if sample.Key == "" {
				continue
			}
			raw := histories[sample.Key]
			// 新建或从停用状态恢复时, netifd 可能稍后才创建 AP 和分类计数器.
			// 用启用时刻作零基准, 使最初一小时的流量也能在页面和整点任务中续算.
			starting := changed && !n.Disabled && (raw == nil || !raw.Started.IsZero() && len(raw.Bands) == 0)
			save := func(key string, bands map[string]openwrt.WANObservation) {
				h := histories[key]
				if h == nil {
					if key != sample.Key && len(bands) == 0 && !starting {
						return
					}
					h = &store.WiFiHistory{
						Bands: make(map[string]store.WANBaseline), Daily: make(map[string]store.WANDay),
					}
					histories[key] = h
				}
				advanceWiFi(h, now, n, bands, changed)
			}
			save(sample.Key, sample.Bands)
			save(wifiInternetKey+sample.Key, sample.Internet)
			save(wifiLANKey+sample.Key, sample.LAN)
		}
		// 即使已删除最后一个热点, 仍由整点任务清理过期历史.
		return true
	})
}

// 接口总量沿用原有热点标识. 各分类独立保存起算时间和基准, 升级前的记录继续归入总量.
const (
	wifiInternetKey = "internet:"
	wifiLANKey      = "lan:"
)

// 每个频段独立计算增量, 共用热点的每日合计. 单侧重建导致的回退可能被另一侧的增长掩盖.
func advanceWiFi(h *store.WiFiHistory, now time.Time, n openwrt.WiFiNetwork, bands map[string]openwrt.WANObservation, changed bool) {
	today := now.Format(time.DateOnly)
	// date 的时间精度为秒. 写入前的补采和写入后的回读可能在同一秒内完成.
	if now.Before(h.Observed) || !changed && now.Equal(h.Observed) || today < h.Observed.Format(time.DateOnly) {
		return
	}
	if h.Started.IsZero() {
		// 记录采样前已经存在但尚无读数的热点. 编辑其它热点时仍等待首个有效读数,
		// 只有此次新增且正在启动的接口可以从零起算.
		if !n.Disabled && len(bands) == 0 && (!changed || !h.Observed.IsZero()) {
			h.Observed = now
			return
		}
		h.Started = now
	}
	lastSample := h.Observed
	h.Observed = now
	if _, ok := h.Daily[today]; !ok {
		h.Daily[today] = store.WANDay{}
	}
	for radio, b := range h.Bands {
		if n.Disabled || radio != n.Radio && radio != n.Secondary {
			// 停用前的补采缺少此频段时, 删除基准后已无法补回尾段.
			// 保留已知读数且标注缺口, 使总量仍可采用完整的接口统计.
			if b.IfIndex == 0 || b.Observed.Before(lastSample) {
				markInterfaceGap(h.Daily, today)
				if !b.Observed.IsZero() {
					markInterfaceGap(h.Daily, b.Observed.Format(time.DateOnly))
				}
			}
			delete(h.Bands, radio)
		}
	}
	if n.Disabled {
		return
	}
	for _, radio := range [...]string{n.Radio, n.Secondary} {
		if radio == "" {
			continue
		}
		o, ok := bands[radio]
		b, known := h.Bands[radio]
		if !ok {
			if changed && !known {
				// 新建, 启用或扩频后 netifd 可能仍在启动. 用空接口标记起点,
				// 首次读到新接口时计入从启用到该次采样之间的字节.
				h.Bands[radio] = store.WANBaseline{Observed: now}
				continue
			}
			// 暂时读不到时保留原基准. 当天恢复后可用连续的接口计数补回中间增量.
			if b.Observed.IsZero() {
				// 此频段在写入前已配置, 用空基准标记首次有效读数仍待取得.
				h.Bands[radio] = b
				markInterfaceGap(h.Daily, today)
			} else if previous := b.Observed.Format(time.DateOnly); previous != today {
				markInterfaceGap(h.Daily, previous)
				markInterfaceGap(h.Daily, today)
			}
			continue
		}
		if known && b.IfIndex != 0 && (o.BootID != b.BootID || o.IfIndex != b.IfIndex ||
			o.Traffic.Upload < b.Upload || o.Traffic.Download < b.Download) {
			// 旧接口在上次采样和重建之间的尾段可能丢失, 保留已确认的部分.
			markInterfaceGap(h.Daily, b.Observed.Format(time.DateOnly))
			// 重载后 netifd 可能重新编号. 已按热点和频段核对新接口, 计入重建后的读数.
			if o.IfIndex > b.IfIndex {
				b.IfIndex = 0
			}
		}
		o.At = now
		advanceInterface(&b, h.Daily, o)
		h.Bands[radio] = b
	}
}
