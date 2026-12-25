package dnsstats

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"sort"
	"time"

	"capybara/internal/dnsstats/model"
)

type History interface {
	ReadDNS(context.Context, int64, int64, int64, func(model.Minute)) error
}

type DeviceRanking struct {
	model.Ranking
	DeviceName string `json:"deviceName,omitempty"`
}

type Report struct {
	Revision         string            `json:"revision"`
	Enhanced         bool              `json:"enhanced"`
	Since            int64             `json:"since"`
	Live             bool              `json:"live"`
	SampledAt        int64             `json:"sampledAt"`
	Start            time.Time         `json:"start"`
	Step             int64             `json:"step"`
	Points           []model.Minute    `json:"points"`
	Sources          map[string]uint64 `json:"sources"`
	SubscriptionHits map[string]uint64 `json:"subscriptionHits"`
	Hits             map[string]uint64 `json:"hits"`
	Domains          []model.Ranking   `json:"domains"`
	Devices          []DeviceRanking   `json:"devices"`
	Warning          string            `json:"warning,omitempty"`
}

// 五档与流量统计共用自然日口径, 当天也占一个日期.
func Period(period string) (int, bool) {
	switch period {
	case "1d":
		return 1, true
	case "3d":
		return 3, true
	case "7d":
		return 7, true
	case "30d":
		return 30, true
	case "90d":
		return 90, true
	}
	return 0, false
}

func (r *Report) add(v model.Minute) {
	// 夏令时切换日可能有 23 或 25 小时, 按相邻的本地零点归属采样.
	i := sort.Search(len(r.Points), func(i int) bool { return r.Points[i].At > v.At }) - 1
	if i < 0 {
		return
	}
	r.Sources = model.Merge(r.Sources, v.Sources)
	r.SubscriptionHits = model.Merge(r.SubscriptionHits, v.SubscriptionHits)
	r.Hits = model.Merge(r.Hits, v.Hits)
	v.Sources, v.SubscriptionHits, v.Hits = nil, nil, nil
	v.Domains, v.Devices = nil, nil
	r.Points[i].Add(v)
}

// 页面读取先复制内存缓冲, 再叠加服务最新计数. GET 始终保留 cron 的原始游标.
func (c Collector) Report(ctx context.Context, db History, now time.Time, days int) Report {
	sec := now.Unix()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	r := Report{Start: today, Step: 86400, Points: make([]model.Minute, days),
		Sources: map[string]uint64{}, Hits: map[string]uint64{}, SubscriptionHits: map[string]uint64{},
		Devices: []DeviceRanking{}}
	for i := range r.Points {
		r.Points[i].At = today.AddDate(0, 0, i+1-days).Unix()
	}
	p, err := c.load()
	if err != nil || p.At > sec {
		p = pending{Minutes: map[int64]*model.Minute{}, Warning: "采样缓冲暂时不可用"}
	}
	r.SampledAt, r.Warning = p.At, p.Warning
	if p.At > 0 && sec-p.At > 150 {
		r.Warning = "采样已中断, 请检查 cron 运行状态"
	}
	// 若上次在提交归档后中断, 以暂存的完整小时为准, 避免重叠统计.
	until := sec + 1
	for at := range p.Minutes {
		until = min(until, at-at%3600)
		if at < p.cutoff() && r.Warning == "" {
			r.Warning = "历史归档待重试, 正在显示内存中的统计"
		}
	}
	var ranks reportRanks
	add := func(v model.Minute) {
		if v.At >= r.Points[0].At && v.At <= sec {
			r.add(v)
			ranks.add(v)
		}
	}
	if err := db.ReadDNS(ctx, r.Step, r.Points[0].At, until, add); err != nil {
		r.Warning = "部分 DNS 历史读取失败"
	}
	s, err := c.Rules(ctx)
	if err == nil {
		p.overlay(s, sec)
		r.Live = true
	} else if !errors.Is(err, os.ErrNotExist) {
		r.Warning = "域名规则统计暂时不可用"
	}
	if c.DoH != nil {
		_, rows, err := c.DoH(ctx, now, p.DoH)
		if err != nil {
			r.Warning = "DoH 统计暂时不可用"
		} else {
			for _, row := range rows {
				if row.At <= sec && row.At >= sec-360 {
					p.add(row)
				}
			}
		}
	}
	for _, at := range slices.Sorted(maps.Keys(p.Minutes)) {
		add(*p.Minutes[at])
	}
	r.Domains = ranks.domains.top()
	for _, row := range ranks.devices.top() {
		r.Devices = append(r.Devices, DeviceRanking{Ranking: row})
	}
	return r
}
