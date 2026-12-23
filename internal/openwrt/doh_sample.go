package openwrt

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/doh"
)

// monitor 在 tmpfs 只保留近期的轮次汇总. 接口重载产生的事件只记录状态切换.
type dohRound struct {
	At, ChangedAt int64
	State         string
	Check         bool
	Successes     uint64
	LatencyMS     uint64
}

type dohHistory struct {
	doh.Health
	Epoch, Serial int64
	Recent        []dohRound
}

func (h dohHistory) valid(s dohSettings, now int64) bool {
	validState := func(state string) bool { return state == "running" || state == "fallback" || state == "failed" }
	if !validState(h.State) || len(h.Results) != len(s.Providers) || h.Generation != s.Generation ||
		h.CheckedAt < now-120 || h.CheckedAt > now || h.ChangedAt <= 0 || h.ChangedAt > now {
		return false
	}
	if len(h.Recent) == 0 {
		return h.Epoch == 0 && h.Serial == 0
	}
	if len(h.Recent) > 16 || h.Epoch <= 0 || h.Serial < int64(len(h.Recent)) {
		return false
	}
	last := h.Epoch
	for _, r := range h.Recent {
		if !validState(r.State) || r.At < last || r.At > now || r.ChangedAt <= 0 || r.ChangedAt > r.At ||
			r.Successes > uint64(len(s.Providers)) || r.LatencyMS > r.Successes*60000 || r.LatencyMS < r.Successes {
			return false
		}
		last = r.At
	}
	return h.Recent[len(h.Recent)-1].State == h.State
}

// SampleDoH 仅读取受管配置和监测进程已发布的快照, 统计可用性独立于 dnsmasq 的 CHAOS 支持.
func (c *Client) SampleDoH(ctx context.Context, now time.Time, previous model.DoHState) (model.DoHState, []model.Minute, error) {
	var empty model.DoHState
	if ctx.Err() != nil {
		return previous, nil, ctx.Err()
	}
	config, err := c.dohRead(dohFile)
	if err != nil || config == "" {
		return empty, nil, err
	}
	settings, err := parseDoH(config)
	if err != nil || !settings.Enabled {
		return empty, nil, err
	}
	ready := func() bool {
		_, err := os.Lstat(c.dohPath(dohJournal))
		return os.IsNotExist(err)
	}
	if !ready() {
		return empty, nil, nil
	}
	raw, err := c.dohRead(dohHealth)
	var h dohHistory
	if err != nil || json.Unmarshal([]byte(raw), &h) != nil || !h.valid(settings, now.Unix()) {
		// 短暂缺失时保留已消费的探测游标, 上游计数待下一次可用时重新建基线.
		previous.Counters = nil
		return previous, nil, err
	}
	// 单独读取累计值, 确保只使用本轮来自本机 DNS 的数据.
	var counters []model.DoHCounter
	var counterEpoch string
	if h.State == "running" {
		results := make([]doh.Result, len(settings.Providers))
		counterEpoch, _ = c.upstreamMetrics(ctx, settings, results)
		for _, r := range results {
			if r.Queries == nil || r.Errors == nil {
				counters = nil
				break
			}
			counters = append(counters, model.DoHCounter{Queries: *r.Queries, Errors: *r.Errors})
		}
	}
	if ctx.Err() != nil {
		return previous, nil, ctx.Err()
	}
	if current, err := c.dohRead(dohFile); err != nil || current != config || !ready() {
		return empty, nil, err
	}
	next, minutes := h.sample(now.Unix(), previous, counters, counterEpoch)
	return next, minutes, nil
}
