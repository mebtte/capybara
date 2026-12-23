package dnsstats

import (
	"context"
	"errors"
	"os"
	"time"

	"capybara/internal/dnsstats/model"
)

type History interface {
	ReadDNS(context.Context, int64, int64, int64, func(model.Minute)) error
}

type Report struct {
	Revision         string            `json:"revision"`
	Enhanced         bool              `json:"enhanced"`
	Since            int64             `json:"since"`
	Live             bool              `json:"live"`
	SampledAt        int64             `json:"sampledAt"`
	Step             int64             `json:"step"`
	Points           []model.Minute    `json:"points"`
	Sources          map[string]uint64 `json:"sources"`
	SubscriptionHits map[string]uint64 `json:"subscriptionHits"`
	Hits             map[string]uint64 `json:"hits"`
	Domains          []model.Ranking   `json:"domains"`
	Devices          []model.Ranking   `json:"devices"`
	Warning          string            `json:"warning,omitempty"`
}

type Window struct{ Step, Size int64 }

func Period(period string) (Window, bool) {
	switch period {
	case "1h":
		return Window{60, 60}, true
	case "24h":
		return Window{300, 288}, true
	case "7d":
		return Window{3600, 168}, true
	case "30d":
		return Window{86400, 30}, true
	}
	return Window{}, false
}

func (r *Report) add(v model.Minute) {
	diff := v.At - r.Points[0].At
	if diff < 0 || diff/r.Step >= int64(len(r.Points)) {
		return
	}
	r.Sources = model.Merge(r.Sources, v.Sources)
	r.SubscriptionHits = model.Merge(r.SubscriptionHits, v.SubscriptionHits)
	r.Hits = model.Merge(r.Hits, v.Hits)
	v.Sources, v.SubscriptionHits, v.Hits = nil, nil, nil
	r.Points[diff/r.Step].Add(v)
}

// 页面读取先复制内存缓冲, 再叠加服务最新计数. GET 始终保留 cron 的原始游标.
func (c Collector) Report(ctx context.Context, db History, now time.Time, w Window, revision string, enhanced bool) Report {
	sec := now.Unix()
	r := Report{Revision: revision, Enhanced: enhanced, Step: w.Step, Points: make([]model.Minute, w.Size),
		Sources: map[string]uint64{}, Hits: map[string]uint64{}, SubscriptionHits: map[string]uint64{},
		Domains: []model.Ranking{}, Devices: []model.Ranking{}}
	// 小时历史按 UTC 整点保存, 日视图以路由器当前时区相邻的整点作为边界.
	var offset int64
	if w.Step == 86400 {
		_, n := now.Zone()
		offset = int64(n/3600) * 3600
	}
	first := (sec+offset)/w.Step*w.Step - offset - (w.Size-1)*w.Step
	for i := range r.Points {
		r.Points[i].At = first + int64(i)*w.Step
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
	if err := db.ReadDNS(ctx, w.Step, first, until, r.add); err != nil {
		r.Warning = "部分 DNS 历史读取失败"
	}
	s, err := c.Rules(ctx)
	if err == nil {
		p.overlay(s, sec)
		r.Live = true
		if enhanced && s.Token == revision {
			r.Since = s.Since
			r.Domains = append(r.Domains, s.Domains...)
			r.Devices = append(r.Devices, s.Devices...)
		}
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
	for _, v := range p.Minutes {
		if v.At <= sec {
			r.add(*v)
		}
	}
	return r
}
