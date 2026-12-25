package traffic

import (
	"cmp"
	"context"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/store"
)

type ProxyQuery struct {
	Days                       int
	Source, Subscription, Date string
}

type ProxyRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted,omitempty"`
	openwrt.Traffic
}

type ProxyUsage struct {
	History       Report     `json:"history"`
	Devices       []ProxyRow `json:"devices"`
	Subscriptions []ProxyRow `json:"subscriptions"`
	Features      []ProxyRow `json:"features"`
	Reason        string     `json:"reason,omitempty"`
}

var proxyFeatures = map[string]string{
	"dns": "代理 DNS", "test": "节点测速及未归属流量", "rules": "分流规则库更新", "update": "卡皮巴拉更新",
}

// ProxyReport 仅在本次请求的内存快照上计算尚未结算的流量.
// 读数暂不可用时, 历史明细保持可查, 最后一段未确认的日期标明缺失.
func ProxyReport(ctx context.Context, db *store.Store, now time.Time, snap proxy.TrafficSnapshot, q ProxyQuery, readDeviceNames func(context.Context) map[string]string) (ProxyUsage, error) {
	oldest := now.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	h, err := db.ProxyTrafficHistory(ctx, oldest)
	if err != nil {
		return ProxyUsage{}, err
	}
	today := now.Format(time.DateOnly)
	last := h.Observed.Format(time.DateOnly)
	reason := snap.Reason
	switch {
	case today < last:
		reason = "路由器日期早于最近采样时间, 正在等待校时"
		h.Incomplete[today] = true
	case snap.Enabled && snap.Epoch == "":
		reason = cmp.Or(reason, "正在等待代理流量计数")
		h.Incomplete[last], h.Incomplete[today] = true, true
		if snap.Subscriptions != nil {
			proxyLabels(&h, snap.Subscriptions, today)
		}
	case !snap.Enabled && snap.Epoch == "" && h.Started.IsZero():
		proxyLabels(&h, snap.Subscriptions, today)
	case now.After(h.Observed):
		advanceProxy(&h, now, snap)
	case now.Equal(h.Observed):
		// 整点事务可能已结算同一秒稍后的读数, 以该事务为准.
		proxyLabels(&h, snap.Subscriptions, today)
	}
	if !snap.Enabled {
		reason = cmp.Or(reason, "代理已停用, 流量统计已暂停")
	}
	// 计数器长时间不可用时, 只读查询也按当前的保留窗口隐藏过期订阅.
	for id, label := range h.Subscriptions {
		if label.Deleted != "" && label.Deleted < oldest {
			delete(h.Subscriptions, id)
		}
	}
	if q.Date != "" && (q.Date < oldest || q.Date > today || q.Date < h.Started.Format(time.DateOnly)) {
		reason = "所选日期已超出统计范围"
	}
	names, err := db.ProxyDeviceLabels(ctx, oldest)
	if err != nil {
		return ProxyUsage{}, err
	}
	result := proxyUsage(h, now, q, names)
	if readDeviceNames != nil {
		applyProxyDeviceNames(ctx, result.Devices, names, readDeviceNames)
	}
	for i, day := range result.History.Daily {
		if day.State == incomplete && (day.Date == q.Date || q.Date == "" && i < q.Days) {
			reason = cmp.Or(reason, "所选时段的代理流量记录不完整, 仅汇总已记录的用量")
			break
		}
	}
	result.Reason = reason
	return result, nil
}

func applyProxyDeviceNames(ctx context.Context, rows []ProxyRow, labels map[string]store.ProxyTrafficLabel, read func(context.Context) map[string]string) {
	eligible := func(row ProxyRow) bool {
		return row.ID != "capybara" && !row.Deleted && !labels[row.ID].IsAlias
	}
	// 当前名称只用于缺少别名的可见设备. 已忘记的设备继续使用留存的名称.
	if !slices.ContainsFunc(rows, eligible) {
		return
	}
	names := read(ctx)
	for i, row := range rows {
		if name := names[row.ID]; name != "" && eligible(row) {
			rows[i].Name = name
		}
	}
}

type proxyTotals map[string]total

func (rows proxyTotals) add(id string, data store.TrafficCounts) {
	sum := rows[id]
	sum.add(openwrt.Traffic(data))
	rows[id] = sum
}

func (rows proxyTotals) list(names map[string]string, labels map[string]store.ProxyTrafficLabel) []ProxyRow {
	result := make([]ProxyRow, 0, len(rows))
	for id, sum := range rows {
		label := labels[id]
		result = append(result, ProxyRow{
			ID: id, Name: cmp.Or(label.Name, names[id], id), Deleted: label.Deleted != "", Traffic: sum.bytes,
		})
	}
	slices.SortFunc(result, func(a, b ProxyRow) int {
		return cmp.Or(cmp.Compare(b.Upload+b.Download, a.Upload+a.Download), cmp.Compare(a.ID, b.ID))
	})
	return result
}

// 同一条用量仅计入一个来源和一个订阅. 两张列表各保留另一维的筛选,
// 图表取两者交集. 日期选择只改变列表范围, 保留整段趋势供逐日查看.
func proxyUsage(h store.ProxyTrafficHistory, now time.Time, q ProxyQuery, names map[string]store.ProxyTrafficLabel) ProxyUsage {
	first := now.AddDate(0, 0, 1-q.Days).Format(time.DateOnly)
	last := now.Format(time.DateOnly)
	if q.Date != "" {
		first, last = q.Date, q.Date
	}
	devices, subscriptions, features := proxyTotals{}, proxyTotals{}, proxyTotals{}
	names["capybara"] = store.ProxyTrafficLabel{Name: "卡皮巴拉"}
	if q.Source != "" {
		devices[q.Source] = total{}
	}
	if q.Subscription != "" {
		subscriptions[q.Subscription] = total{}
	}
	if q.Source == "capybara" {
		for id := range proxyFeatures {
			features[id] = total{}
		}
	}
	report := dailyReport(now, h.Started, true, func(date string) (openwrt.Traffic, bool) {
		counts, ok := h.Daily[date]
		var sum total
		for key, row := range counts {
			device := key.Source
			if _, system := proxyFeatures[device]; system {
				device = "capybara"
			}
			sourceMatch := q.Source == "" || q.Source == device
			subMatch := q.Subscription == "" || q.Subscription == key.Subscription
			if sourceMatch && subMatch {
				sum.add(openwrt.Traffic(row))
			}
			if date < first || date > last {
				continue
			}
			if sourceMatch {
				subscriptions.add(key.Subscription, row)
			}
			if subMatch {
				devices.add(device, row)
				if device == "capybara" && q.Source == device {
					features.add(key.Source, row)
				}
			}
		}
		return sum.bytes, ok && !h.Incomplete[date] && !sum.overflow
	})
	return ProxyUsage{
		History: report, Devices: devices.list(nil, names),
		Subscriptions: subscriptions.list(nil, h.Subscriptions), Features: features.list(proxyFeatures, nil),
	}
}
