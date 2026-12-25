package store

import (
	"encoding/json"

	"capybara/internal/dnsstats/model"
)

const dnsHistoryRankLimit = 64

func addDNSHistory(bin *model.Minute, row model.Minute, hourly bool) {
	domains, devices := row.Domains, row.Devices
	row.Domains, row.Devices = nil, nil
	bin.Add(row)
	if hourly {
		// 仅小时归档供自然日报表读取排行. 累计全小时的候选后再缩减, 保留跨分钟的热点.
		bin.Domains = mergeDNSHistoryRanks(bin.Domains, domains, model.MinuteDomainLimit, 253)
		bin.Devices = mergeDNSHistoryRanks(bin.Devices, devices, model.MinuteDeviceLimit, 45)
	}
}

func mergeDNSHistoryRanks(dst, counts map[string]uint64, limit, nameLimit int) map[string]uint64 {
	if len(counts) == 0 || len(counts) > limit {
		return dst
	}
	if dst == nil {
		dst = make(map[string]uint64, len(counts))
	}
	for name, count := range counts {
		if len(name) > 0 && len(name) <= nameLimit && count > 0 {
			dst[name] += count
		}
	}
	return dst
}

func limitDNSHistoryRanks(counts map[string]uint64, budget int) map[string]uint64 {
	if len(counts) == 0 {
		return nil
	}
	result := make(map[string]uint64, min(len(counts), dnsHistoryRankLimit))
	for _, row := range model.TopRankings(counts, dnsHistoryRankLimit) {
		key, _ := json.Marshal(row.Name)
		// 键已经包含引号, 再为计数及分隔符按最大长度预留空间.
		budget -= len(key) + 22
		if budget < 0 {
			break
		}
		result[row.Name] = row.Count
	}
	return result
}
