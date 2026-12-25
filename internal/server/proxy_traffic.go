package server

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/traffic"
)

// 同一秒内刷新多个页面只读取一次系统计数. 订阅和服务变更立即淘汰旧读数,
// 定时采样和启停结算始终读取现场, 各页面只在自己的内存副本上计算增量.
type proxyTrafficReads struct {
	mu   sync.Mutex
	at   time.Time
	snap proxy.TrafficSnapshot

	namesMu sync.Mutex
	namesAt time.Time
	names   map[string]string
}

func (p *proxyTrafficReads) clear() {
	p.mu.Lock()
	p.at, p.snap = time.Time{}, proxy.TrafficSnapshot{}
	p.mu.Unlock()
}

func (p *proxyTrafficReads) read(ctx context.Context, now time.Time, manager proxyManager) (proxy.TrafficSnapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return proxy.TrafficSnapshot{}, err
	}
	if p.at.Unix() == now.Unix() && p.at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return p.snap, nil
	}
	snap, err := manager.Traffic(ctx)
	if err == nil {
		p.at, p.snap = now, snap
	}
	return snap, err
}

func (p *proxyTrafficReads) deviceNames(ctx context.Context, now time.Time, r router) map[string]string {
	// 名称查询独立限时. 同秒的流量请求共用一次设备清单, 查询失败时保留历史标签.
	check, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	p.namesMu.Lock()
	defer p.namesMu.Unlock()
	if check.Err() != nil {
		return nil
	}
	if p.namesAt.Unix() == now.Unix() {
		return p.names
	}
	inventory, err := r.DeviceInventory(check)
	if err != nil {
		if ctx.Err() == nil {
			p.namesAt, p.names = now, nil
		}
		return nil
	}
	names := make(map[string]string, len(inventory.Online)+len(inventory.Configured))
	for _, devices := range [][]openwrt.Device{inventory.Online, inventory.Configured} {
		for _, device := range devices {
			if device.Hostname != "" {
				names[device.MAC] = device.Hostname
			}
		}
	}
	p.namesAt, p.names = now, names
	return names
}

// 代理启停和删除时及时保存统计. 系统操作已完成, 采样故障由后续整点任务续算.
func (a *api) sampleProxyUsage(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	if err := traffic.SampleProxy(ctx, a.router, a.db, a.proxy.Traffic); err != nil {
		diagnostics.Warn(ctx, "traffic.read", "failed", diagnostics.Reason("unavailable"))
	}
}

func proxyTrafficQuery(raw string) (traffic.ProxyQuery, bool) {
	q := traffic.ProxyQuery{Days: 7}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, false
	}
	for key, list := range values {
		if len(list) != 1 || list[0] == "" {
			return q, false
		}
		value := list[0]
		switch key {
		case "days":
			switch value {
			case "1", "3", "7", "30", "90":
				q.Days, _ = strconv.Atoi(value)
			default:
				return q, false
			}
		case "date":
			if _, err := time.Parse(time.DateOnly, value); err != nil {
				return q, false
			}
			q.Date = value
		case "source":
			if value != "capybara" && openwrt.DeviceMAC(value) != value {
				return q, false
			}
			q.Source = value
		case "subscription":
			if !proxy.ValidOutletID(value) || value[0] != 's' {
				return q, false
			}
			q.Subscription = value
		default:
			return q, false
		}
	}
	return q, true
}

func (a *api) proxyTraffic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	q, ok := proxyTrafficQuery(r.URL.RawQuery)
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	now, err := a.router.LocalTime(r.Context())
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	snap, err := a.proxyReads.read(ctx, now, a.proxy)
	cancel()
	if err != nil {
		snap = proxy.TrafficSnapshot{Enabled: true, Reason: "代理流量计数暂时不可用, 已保留历史统计"}
	}
	report, err := traffic.ProxyReport(r.Context(), a.db, now, snap, q, func(ctx context.Context) map[string]string {
		return a.proxyReads.deviceNames(ctx, now, a.router)
	})
	if err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	}
	writeJSON(w, report)
}
