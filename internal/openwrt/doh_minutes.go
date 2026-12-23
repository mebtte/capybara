package openwrt

import "capybara/internal/dnsstats/model"

type dohMinutes map[int64]*model.Minute

func (m dohMinutes) at(t int64) *model.Minute {
	t -= t % 60
	if m[t] == nil {
		m[t] = &model.Minute{At: t, DoH: true}
	}
	return m[t]
}

// 回退区间按 [开始, 结束) 与各分钟的交集分摊. 每次采样只结算游标之后的秒数.
func (m dohMinutes) fallback(start, end int64) {
	for start < end {
		row := m.at(start)
		next := min(row.At+60, end)
		row.FallbackSeconds += uint64(next - start)
		start = next
	}
}

func (m dohMinutes) upstream(at int64, before, after []model.DoHCounter) {
	if len(before) == 0 || len(before) != len(after) {
		return
	}
	var queries, failures uint64
	for i, v := range after {
		if v.Queries < before[i].Queries || v.Errors < before[i].Errors {
			return
		}
		queries += v.Queries - before[i].Queries
		failures += v.Errors - before[i].Errors
	}
	row := m.at(at)
	row.Upstream, row.Requests, row.Failures = true, queries, failures
}

// 旧版监测脚本只提供最近的一轮. 接口刷新保留 checkedAt, 状态切换使用 changedAt.
func (h dohHistory) latest() dohRound {
	r := dohRound{At: h.CheckedAt, ChangedAt: h.ChangedAt, State: h.State, Check: true}
	for _, result := range h.Results {
		if result.Reason == "" && result.LatencyMs > 0 && result.LatencyMs <= 60000 {
			r.Successes++
			r.LatencyMS += uint64(result.LatencyMs)
		}
	}
	return r
}

func (h dohHistory) sample(now int64, prev model.DoHState, counters []model.DoHCounter, counterEpoch string) (model.DoHState, []model.Minute) {
	if now == prev.At {
		return prev, nil
	}
	next := model.DoHState{At: now, Generation: h.Generation, Epoch: h.Epoch, Serial: h.Serial,
		CheckedAt: h.CheckedAt, Fallback: h.State == "fallback", Counters: counters, CounterEpoch: counterEpoch}
	// 配置切换, 监测进程重启, 时间回拨及超出缓存时长均建立新基线.
	continuous := prev.Generation == h.Generation && prev.Epoch == h.Epoch && prev.At > 0 && now > prev.At && now-prev.At <= 120 &&
		h.CheckedAt >= prev.CheckedAt && prev.Serial <= h.Serial && prev.Serial >= h.Serial-int64(len(h.Recent))
	start := now - 60
	if continuous {
		start = prev.At
	} else if prev.At < now {
		start = max(start, prev.At)
	}
	rows := dohMinutes{}
	if continuous {
		rows.at(start)
	}
	var fallback int64
	if continuous && prev.Fallback && !(len(h.Recent) == 0 && next.Fallback && h.ChangedAt > start) {
		fallback = start
	}
	changes := func(state string, changedAt int64) {
		if state == "fallback" && fallback == 0 {
			fallback = max(start, changedAt)
			if changedAt >= start {
				rows.at(changedAt).Fallbacks++
			}
		} else if state != "fallback" && fallback != 0 {
			rows.fallback(fallback, changedAt)
			fallback = 0
		}
	}
	rounds := h.Recent
	if len(rounds) == 0 {
		if !continuous || h.CheckedAt > prev.CheckedAt {
			rounds = []dohRound{h.latest()}
		}
	} else if continuous {
		rounds = rounds[int64(len(rounds))-(h.Serial-prev.Serial):]
	}
	for _, r := range rounds {
		if r.At < start {
			continue
		}
		changes(r.State, r.ChangedAt)
		if r.Check {
			row := rows.at(r.At)
			row.Checks++
			if r.Successes > 0 {
				row.Healthy++
				row.LatencyMS += r.LatencyMS
				row.LatencyCount += r.Successes
			}
		}
	}
	changes(h.State, h.ChangedAt)
	if fallback != 0 {
		rows.fallback(fallback, now)
	}
	// 转发器重启或在原生计数与转发器之间切换时, 只重建上游基线, 保留本轮健康记录.
	if continuous && h.ChangedAt <= start && prev.CounterEpoch == counterEpoch {
		rows.upstream(start, prev.Counters, counters)
	}
	var result []model.Minute
	for t := start - start%60; t <= now; t += 60 {
		if row := rows[t]; row != nil {
			result = append(result, *row)
		}
	}
	return next, result
}
