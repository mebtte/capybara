package proxy

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"capybara/internal/openwrt"
	"capybara/internal/proxy/meter"
)

// TrafficSnapshot 只向历史采样层传递计数与展示名. 同一 Epoch 内按累计值结算.
type TrafficSnapshot struct {
	Epoch         string
	Enabled       bool
	Reason        string
	Subscriptions map[string]string
	Counts        []TrafficCount
}

type TrafficCount struct {
	Source, Subscription, Name string
	Upload, Download           uint64
}

func ReadTraffic(ctx context.Context) (TrafficSnapshot, error) { return New().Traffic(ctx) }

func (m *Manager) Traffic(ctx context.Context) (TrafficSnapshot, error) {
	c, _, err := m.load()
	if err != nil {
		return TrafficSnapshot{}, err
	}
	if m.Pending() {
		return TrafficSnapshot{}, ErrBusy
	}
	snap := TrafficSnapshot{Enabled: c.Enabled, Subscriptions: make(map[string]string, len(c.Subscriptions))}
	for _, s := range c.Subscriptions {
		if s.ID[0] != 's' || !validText(s.Name, 64) {
			return TrafficSnapshot{}, ErrConflict
		}
		snap.Subscriptions[s.ID] = s.Name
	}
	dir := runDir
	if m.root != Root {
		dir = filepath.Join(m.root, "run")
	}
	if c.Enabled {
		if !exists(filepath.Join(dir, "active")) {
			snap.Reason = "代理服务已停止, 启动后继续统计"
		} else if !exists(filepath.Join(dir, "meter.ready")) {
			snap.Reason = "代理流量统计尚未就绪, 请检查代理服务和策略路由"
		} else if exists(filepath.Join(dir, "meter.partial")) {
			snap.Reason = "部分出口正在同步, 该时段统计可能有偏差"
		}
	}
	counters, err := meter.Read(ctx, dir)
	if errors.Is(err, os.ErrNotExist) {
		return snap, nil
	}
	if err != nil {
		return TrafficSnapshot{}, err
	}
	snap.Epoch = counters.Epoch
	for _, r := range counters.Counts {
		// 已撤销的设备和订阅仍可能有旧连接. 与当前配置独立校验运行时标识和历史名.
		switch r.Source {
		case "dns", "test", "rules", "update":
		default:
			if r.Source == "" || openwrt.DeviceMAC(r.Source) != r.Source {
				return TrafficSnapshot{}, ErrConflict
			}
		}
		name := r.Name
		if live, ok := snap.Subscriptions[r.Subscription]; ok {
			name = live
		}
		if !ValidOutletID(r.Subscription) || r.Subscription[0] != 's' || !validText(name, 64) {
			return TrafficSnapshot{}, ErrConflict
		}
		snap.Counts = append(snap.Counts, TrafficCount{r.Source, r.Subscription, name, r.Upload, r.Download})
	}
	return snap, nil
}
