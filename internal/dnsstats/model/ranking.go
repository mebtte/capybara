package model

import (
	"cmp"
	"slices"
)

const (
	MinuteDomainLimit = 256
	MinuteDeviceLimit = 128
)

// TopRankings 优先保留计数较多的条目, 同频时按名称排序.
func TopRankings(counts map[string]uint64, limit int) []Ranking {
	rows := make([]Ranking, 0, len(counts))
	for name, count := range counts {
		rows = append(rows, Ranking{Name: name, Count: count})
	}
	slices.SortFunc(rows, func(a, b Ranking) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name))
	})
	return rows[:min(len(rows), limit)]
}

// 同一分钟可能包含一次服务重启前后的样本. 保留已记录条目, 按频次补满剩余空间.
func mergeMinuteRankings(dst, src map[string]uint64, limit int) map[string]uint64 {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]uint64, min(limit, len(src)))
	}
	if len(dst)+len(src) <= limit {
		for key, count := range src {
			dst[key] += count
		}
		return dst
	}
	var newCounts map[string]uint64
	if len(dst) < limit {
		newCounts = make(map[string]uint64, len(src))
	}
	for key, count := range src {
		if _, found := dst[key]; found {
			dst[key] += count
		} else if newCounts != nil {
			newCounts[key] = count
		}
	}
	if newCounts != nil {
		for _, row := range TopRankings(newCounts, limit-len(dst)) {
			dst[row.Name] = row.Count
		}
	}
	return dst
}
