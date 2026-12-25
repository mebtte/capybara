package model

// 用于合并单分钟内的多个来源, 以及从较细的时间粒度汇总到较粗的时间粒度.
func (m *Minute) Add(v Minute) {
	m.Rules = m.Rules || v.Rules
	m.DoH = m.DoH || v.DoH
	m.Upstream = m.Upstream || v.Upstream
	m.Queries += v.Queries
	m.Blocked += v.Blocked
	m.Mapped += v.Mapped
	m.Allowed += v.Allowed
	m.Requests += v.Requests
	m.Failures += v.Failures
	m.Checks += v.Checks
	m.Healthy += v.Healthy
	m.LatencyMS += v.LatencyMS
	m.LatencyCount += v.LatencyCount
	m.Fallbacks += v.Fallbacks
	m.FallbackSeconds += v.FallbackSeconds
	m.Sources = Merge(m.Sources, v.Sources)
	m.Hits = Merge(m.Hits, v.Hits)
	m.SubscriptionHits = Merge(m.SubscriptionHits, v.SubscriptionHits)
	m.Domains = mergeMinuteRankings(m.Domains, v.Domains, MinuteDomainLimit)
	m.Devices = mergeMinuteRankings(m.Devices, v.Devices, MinuteDeviceLimit)
}

func Merge(dst, src map[string]uint64) map[string]uint64 {
	// 限制短时间内反复整批更换配置产生的历史标识. 总查询量和拦截量单独累计.
	const limit = 1024
	if len(src) > 0 && dst == nil {
		dst = make(map[string]uint64, min(limit, len(src)))
	}
	for key, count := range src {
		if len(dst) < limit || dst[key] != 0 {
			dst[key] += count
		}
	}
	return dst
}
