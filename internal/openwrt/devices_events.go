package openwrt

import (
	"context"
	"slices"
	"sync"
	"time"

	"capybara/internal/diagnostics"
)

type DeviceEventKind uint8

const (
	DeviceEventsReady DeviceEventKind = iota + 1
	DeviceRefresh
	DeviceWiFiJoin
	DeviceWiFiLeave
	DeviceBridgeJoin
	DeviceBridgeLeave
	DeviceReachable
	DeviceUnreachable
)

// DeviceEvent 由路由器本机发出. hostapd 确认接入的时间可用于历史, 网络表变化用于触发核对.
type DeviceEvent struct {
	Kind                                DeviceEventKind
	MAC, Interface, SSID, Band, Address string
}

// WatchDeviceEvents 分开管理两路订阅, 其中一路重连时另一路照常接收事件.
// emit 可由两个监听器并发调用. 上下文取消后等待两者释放资源.
func (c *Client) WatchDeviceEvents(ctx context.Context, emit func(DeviceEvent)) {
	notify := func(e DeviceEvent) {
		reading := c.deviceReads.Load() != 0
		if c.eventScope.Load().accept(e, reading) {
			emit(e)
		}
	}
	var listeners sync.WaitGroup
	listeners.Go(func() { runDeviceListener(ctx, "devices.wifi_events", watchWiFiDevices, notify) })
	listeners.Go(func() { runDeviceListener(ctx, "devices.network_events", watchNetworkDevices, notify) })
	listeners.Wait()
}

// 监听中断后退避重连. 订阅就绪时要求补采, 覆盖服务重载或接收缓冲区溢出期间的变化.
func runDeviceListener(ctx context.Context, action string, watch func(context.Context, func(DeviceEvent)) error, emit func(DeviceEvent)) {
	delay := time.Second
	failed := false
	for ctx.Err() == nil {
		start := time.Now()
		watch(ctx, func(e DeviceEvent) {
			if e.Kind == DeviceEventsReady && failed {
				diagnostics.Info(ctx, action, "recovered")
				failed = false
			}
			emit(e)
		})
		if ctx.Err() != nil {
			return
		}
		if !failed {
			diagnostics.Warn(ctx, action, "retry", diagnostics.Reason("listener"))
			failed = true
		}
		if time.Since(start) >= time.Minute {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
			delay = min(delay*2, time.Minute)
		}
	}
}

// 每次成功采集后整体替换, 与在线列表共用 LAN, WAN, 网桥和本机 MAC 的判断.
type deviceEventScope struct {
	wan       []string
	local     map[string]bool
	wired     map[string]bool
	neighbors map[string]string
	online    map[string]*Device
}

func (s *deviceEventScope) accept(e DeviceEvent, reading bool) bool {
	if e.Kind == DeviceEventsReady || e.Kind == DeviceRefresh {
		return true
	}
	if e.MAC == "" || e.Interface == "" || s != nil && (s.local[e.MAC] || slices.Contains(s.wan, e.Interface)) {
		return false
	}
	if e.Kind == DeviceWiFiJoin || e.Kind == DeviceWiFiLeave {
		return true
	}
	if s == nil {
		return true
	}
	// 读取中可能先断开再接回原端口. 继续过滤内网接口, 暂停按旧名单去重.
	d := s.online[e.MAC]
	switch e.Kind {
	case DeviceBridgeJoin:
		return s.wired[e.Interface] && (reading || d == nil || d.Interface != e.Interface)
	case DeviceBridgeLeave:
		return s.wired[e.Interface] && (reading || d != nil && d.Interface == e.Interface)
	case DeviceReachable:
		return s.neighbors[e.Interface] != "" && (reading || d == nil || !slices.Contains(d.Addresses, e.Address))
	case DeviceUnreachable:
		// 已关联 WiFi 或在网桥上学到的设备会频繁进入 STALE, 只核对依靠邻居可达性上线的设备.
		return s.neighbors[e.Interface] != "" && (reading || d != nil && d.Interface == e.Interface && d.Connection != "wifi")
	}
	return false
}
