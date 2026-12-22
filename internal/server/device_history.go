package server

import (
	"context"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const (
	deviceRetention     = 180 * 24 * time.Hour
	deviceCheckInterval = 15 * time.Minute
	deviceSaveInterval  = deviceCheckInterval
)

type observation struct {
	store.DeviceHistory
	saved int64
	since time.Time
}

type deviceHistory struct {
	// 后台采样, 页面刷新和忘记设备从读取在线快照起串行, 防止旧请求重新插入已删除的历史.
	mu      sync.Mutex
	recent  map[string]observation
	wifi    deviceWiFiEvents
	edits   sync.RWMutex
	failure string
}

func (a *api) sampleDevices(ctx context.Context) bool {
	h := &a.history
	h.mu.Lock()
	defer h.mu.Unlock()
	start := time.Now()
	rows, err := a.router.Devices(ctx)
	if err != nil {
		h.report(ctx, "unavailable")
		return false
	}
	return h.observe(ctx, a.db, rows, start) == nil
}

// 合并连续在线期间的写入, 设备首次出现和离开时立即保存. 仅保留当前在线或等待写入的记录.
func (h *deviceHistory) observe(ctx context.Context, db *store.Store, rows []openwrt.Device, now time.Time) error {
	events := h.applyWiFiEvents()
	live := make(map[string]observation, len(rows))
	for _, d := range rows {
		prev := h.recent[d.MAC]
		row := store.DeviceHistory{
			MAC: d.MAC, Hostname: d.AutoHostname(), Addresses: d.Addresses,
			Connection: d.Connection, Interface: d.Interface, SSID: d.SSID, Band: d.Band, LastSeen: now.Unix(),
		}
		// 关联和地址分配可能出现在不同轮次, 沿用最近一次识别到的自动名称和地址.
		if row.Hostname == "" {
			row.Hostname = prev.Hostname
		}
		if len(row.Addresses) == 0 {
			row.Addresses = prev.Addresses
		}
		// 临近离线时可达邻居有时只剩网桥名称. 历史沿用最近一次确认的接入方式.
		if row.Connection == "unknown" && prev.Connection != "" {
			row.Connection, row.Interface, row.SSID, row.Band = prev.Connection, prev.Interface, prev.SSID, prev.Band
		}
		if row.Connection == "wifi" && row.SSID == "" && row.Interface == prev.Interface {
			row.SSID = prev.SSID
		}
		// 扫描期间已在新热点授权时, 当前快照可能仍指向旧热点. 以较新的事件为准.
		if e := events[d.MAC]; e.at.After(now) {
			if e.Kind == openwrt.DeviceWiFiJoin {
				row.Connection, row.Interface, row.SSID, row.Band = prev.Connection, prev.Interface, prev.SSID, prev.Band
			}
			if row.Connection == "wifi" && row.Interface == e.Interface {
				row.LastSeen = e.at.Unix()
			}
		}
		// 缺少系统连接时长时, 仅用内存中同一接口的连续观测估算. 设备离线或重新关联后重新计时.
		since := prev.since
		if since.IsZero() || prev.Interface != row.Interface || prev.Connection != row.Connection ||
			(prev.SSID != "" && row.SSID != prev.SSID) ||
			events[d.MAC].Kind == openwrt.DeviceWiFiJoin {
			since = now
		}
		live[d.MAC] = observation{DeviceHistory: row, saved: prev.saved, since: since}
	}

	var batch []store.DeviceHistory
	for mac, seen := range live {
		if seen.saved == 0 || seen.LastSeen-seen.saved >= int64(deviceSaveInterval/time.Second) {
			batch = append(batch, seen.DeviceHistory)
			seen.saved = seen.LastSeen
			live[mac] = seen
		}
	}
	for mac, seen := range h.recent {
		if _, ok := live[mac]; !ok && seen.LastSeen > seen.saved {
			batch = append(batch, seen.DeviceHistory)
		}
	}
	if err := db.RecordDeviceHistory(ctx, batch); err != nil {
		// 保留尚未落盘的观测值, 下一次采样重试, 包括已经离线的设备.
		for _, row := range batch {
			live[row.MAC] = observation{DeviceHistory: row, since: live[row.MAC].since}
		}
		h.recent = live
		h.report(ctx, "database")
		return err
	}
	h.recent = live
	h.report(ctx, "")
	return nil
}

func (h *deviceHistory) report(ctx context.Context, reason string) {
	if ctx.Err() != nil || reason == h.failure {
		return
	}
	h.failure = reason
	if reason != "" {
		diagnostics.Warn(ctx, "devices.history", "retry", diagnostics.Reason(reason))
	} else {
		diagnostics.Info(ctx, "devices.history", "recovered")
	}
}
