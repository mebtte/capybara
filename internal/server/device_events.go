package server

import (
	"context"
	"sync"
	"time"

	"capybara/internal/openwrt"
)

const deviceEventDelay = time.Second

// StartDeviceHistory 同时启动订阅和首次采集. 订阅就绪时再核对启动间隙内的变化.
func (a *api) StartDeviceHistory(parent context.Context) func() {
	ctx, cancel := context.WithCancel(a.logs.Context(parent))
	changed := make(chan struct{}, 1)
	var workers sync.WaitGroup
	workers.Go(func() {
		a.router.WatchDeviceEvents(ctx, func(e openwrt.DeviceEvent) {
			if e.Kind == openwrt.DeviceWiFiJoin || e.Kind == openwrt.DeviceWiFiLeave {
				a.history.wifi.record(e, time.Now())
			}
			// 合并突发通知. 读取快照期间收到的新事件会触发下一轮.
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	})
	workers.Go(func() { a.trackDevices(ctx, changed) })
	return func() {
		cancel()
		workers.Wait()
		flush, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		a.history.mu.Lock()
		defer a.history.mu.Unlock()
		// 在升级或正常停服前连同合并窗口中尚未处理的短连接一起保存.
		a.history.observe(flush, a.db, nil, time.Now())
	}
}

func (a *api) trackDevices(ctx context.Context, changed <-chan struct{}) {
	ticker := time.NewTicker(deviceCheckInterval)
	defer ticker.Stop()
	// 首轮定期核对时再清理, 给路由器启动和校时留出时间. 清理本身已读取全量快照.
	var nextCleanup time.Time
	var pending <-chan time.Time
	retryDelay := 5 * time.Second
	schedule := func(success bool) {
		if success {
			pending, retryDelay = nil, 5*time.Second
		} else {
			pending = time.After(retryDelay)
			retryDelay = min(retryDelay*2, 5*time.Minute)
		}
	}
	schedule(a.sampleDevices(ctx))
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-changed:
			// 以第一条事件为起点, 持续变化也能按时核对. 采集失败时共用退避计时器.
			if pending == nil {
				pending = time.After(deviceEventDelay)
			}
		case <-pending:
			schedule(a.sampleDevices(ctx))
		case now := <-ticker.C:
			if now.Before(nextCleanup) {
				schedule(a.sampleDevices(ctx))
			} else {
				ok := a.expireDevices(ctx)
				if ok {
					nextCleanup = now.Add(24 * time.Hour)
				}
				// 清理快照失败时先重试普通采集, 过期检查留给下一轮定期核对.
				schedule(ok)
			}
		}
	}
}

type deviceWiFiEvents struct {
	mu      sync.Mutex
	pending map[string]deviceWiFiEvent
}

type deviceWiFiEvent struct {
	openwrt.DeviceEvent
	at time.Time
}

// 先按 MAC 留下授权记录, 即使设备在下一次读取列表前已经断开也能保存.
// 单独加锁, 监听器可以在 OpenWrt 查询或 SQLite 写入期间继续接收通知.
func (w *deviceWiFiEvents) record(e openwrt.DeviceEvent, at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending == nil {
		w.pending = make(map[string]deviceWiFiEvent)
	}
	prev, exists := w.pending[e.MAC]
	if e.Kind == openwrt.DeviceWiFiLeave && prev.Kind == openwrt.DeviceWiFiJoin {
		// 漫游时旧热点的离开事件可能晚于新热点的授权.
		if prev.Interface == e.Interface {
			prev.at = at
			w.pending[e.MAC] = prev
		}
		return
	}
	// 长时间采集失败时限制待处理记录数, 恢复后以实际在线快照补齐.
	if exists || len(w.pending) < 4096 {
		w.pending[e.MAC] = deviceWiFiEvent{e, at}
	}
}

// 调用方持有 history.mu. 页面读取, 清理和后台核对都先合并同一批事件.
func (h *deviceHistory) applyWiFiEvents() map[string]deviceWiFiEvent {
	h.wifi.mu.Lock()
	events := h.wifi.pending
	h.wifi.pending = nil
	h.wifi.mu.Unlock()
	if len(events) > 0 && h.recent == nil {
		h.recent = make(map[string]observation)
	}
	for mac, event := range events {
		prev := h.recent[mac]
		if event.Kind == openwrt.DeviceWiFiLeave {
			if prev.Connection != "wifi" || prev.Interface != event.Interface {
				continue
			}
		} else {
			if prev.Interface != event.Interface {
				prev.SSID, prev.Band = event.SSID, event.Band
			} else {
				if event.SSID != "" {
					prev.SSID = event.SSID
				}
				if event.Band != "" {
					prev.Band = event.Band
				}
			}
			prev.MAC, prev.Connection, prev.Interface = mac, "wifi", event.Interface
		}
		prev.LastSeen = event.at.Unix()
		h.recent[mac] = prev
	}
	return events
}
