package traffic

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/store"
)

// SampleProxy 先取得路由器时间和系统读数, 再进入 SQLite 事务.
func SampleProxy(ctx context.Context, device Source, db *store.Store, read func(context.Context) (proxy.TrafficSnapshot, error)) error {
	now, err := device.LocalTime(ctx)
	if err != nil {
		return err
	}
	snap, err := read(ctx)
	if err != nil {
		return err
	}
	return CaptureProxy(ctx, db, now, snap)
}

// CaptureProxy 使用独立代理服务从零开始累计的计数. 首次采样保留本代已有流量,
// 之后只结算相对上一次成功提交的增量. 停用期间仍可结算服务退出前的读数.
func CaptureProxy(ctx context.Context, db *store.Store, now time.Time, snap proxy.TrafficSnapshot) error {
	if snap.Enabled && snap.Epoch == "" {
		return nil
	}
	oldest := now.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	return db.UpdateProxyTraffic(ctx, oldest, func(h *store.ProxyTrafficHistory) bool {
		if !now.After(h.Observed) || now.Format(time.DateOnly) < h.Observed.Format(time.DateOnly) {
			return false
		}
		if h.Observed.IsZero() && snap.Epoch == "" {
			return false
		}
		advanceProxy(h, now, snap)
		return true
	})
}

// advanceProxy 供采样和只读预览共用. 零点第一分钟的差量归前一天.
// 错过分界时保留已有日记录, 以本次计数为新基准, 无法拆分的日期明确标为缺失.
func advanceProxy(h *store.ProxyTrafficHistory, now time.Time, snap proxy.TrafficSnapshot) {
	today := now.Format(time.DateOnly)
	previous := h.Observed.Format(time.DateOnly)
	target := today
	if h.Started.IsZero() {
		h.Started = now
	} else if previous != today {
		if now.Hour() == 0 && now.Minute() == 0 && previous == now.AddDate(0, 0, -1).Format(time.DateOnly) {
			target = previous
		} else if h.Enabled || snap.Enabled {
			h.Incomplete[previous] = true
			if now.Hour() != 0 || now.Minute() != 0 {
				h.Incomplete[today] = true
			}
			target = ""
		}
	}
	if h.Daily[today] == nil {
		h.Daily[today] = make(store.ProxyTrafficCounts)
		if _, marked := h.Incomplete[today]; !marked {
			h.Incomplete[today] = false
		}
	}
	if snap.Epoch != "" && snap.Epoch != h.Epoch {
		// 持续启用时计数代变化意味着上次采样后可能重启或清表.
		// 保留可核实的用量, 标出可能丢失旧表尾段的日期.
		if h.Enabled && snap.Enabled && h.Epoch != "" {
			h.Incomplete[previous], h.Incomplete[today] = true, true
		}
		h.Epoch = snap.Epoch
		h.Baseline = make(store.ProxyTrafficCounts)
	}
	h.Observed, h.Enabled = now, snap.Enabled
	proxyLabels(h, snap.Subscriptions, today)
	for _, count := range snap.Counts {
		key := store.ProxyTrafficKey{Source: count.Source, Subscription: count.Subscription}
		old := h.Baseline[key]
		// 本代计数单调递增. 保留较高读数, 避免迟到的快照或局部回退导致重复累计.
		if count.Upload < old.Upload || count.Download < old.Download {
			h.Incomplete[today] = true
			continue
		}
		if count.Upload == old.Upload && count.Download == old.Download {
			continue
		}
		h.Baseline[key] = store.TrafficCounts{Upload: count.Upload, Download: count.Download}
		if target == "" {
			continue
		}
		if _, ok := h.Subscriptions[key.Subscription]; !ok {
			// 同一采样间隔内添加又删除的订阅, 使用计数器随附的最后显示名称.
			h.Subscriptions[key.Subscription] = store.ProxyTrafficLabel{Name: count.Name, Deleted: today}
		}
		sum := total{bytes: openwrt.Traffic(h.Daily[target][key])}
		sum.add(openwrt.Traffic{Upload: count.Upload - old.Upload, Download: count.Download - old.Download})
		h.Daily[target][key] = store.TrafficCounts(sum.bytes)
		h.Incomplete[target] = h.Incomplete[target] || sum.overflow
	}
}

// 订阅重命名沿用原 ID. 移除后保留最后名称, 同名新订阅独立累计.
func proxyLabels(h *store.ProxyTrafficHistory, active map[string]string, today string) {
	for id, label := range h.Subscriptions {
		if _, ok := active[id]; !ok && label.Deleted == "" {
			label.Deleted = today
			h.Subscriptions[id] = label
		}
	}
	for id, name := range active {
		h.Subscriptions[id] = store.ProxyTrafficLabel{Name: name}
	}
}
