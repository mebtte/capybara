package dnsstats

import (
	"container/heap"
	"maps"
	"slices"

	"capybara/internal/dnsstats/model"
)

const rankingSize = 20

type reportRanks struct {
	domains, devices rankTotals
}

func (r *reportRanks) add(v model.Minute) {
	r.domains.add(v.Domains, 4096)
	r.devices.add(v.Devices, 1024)
}

type rankTotals struct {
	byName map[string]*rankTotal
	queue  rankQueue
}

type rankTotal struct {
	name         string
	score, count uint64
	index        int
}

func (r *rankTotals) add(counts map[string]uint64, limit int) {
	if len(counts) == 0 {
		return
	}
	if r.byName == nil {
		r.byName = make(map[string]*rankTotal, min(limit, len(counts)))
	}
	// 加权 Space-Saving 用最小堆保留候选. 展示值只累计候选入表后的实际命中.
	for _, name := range slices.Sorted(maps.Keys(counts)) {
		count := counts[name]
		if count == 0 {
			continue
		}
		entry := r.byName[name]
		if entry == nil {
			if len(r.queue) < limit {
				entry = &rankTotal{name: name, score: count, count: count}
				r.byName[name] = entry
				heap.Push(&r.queue, entry)
				continue
			}
			entry = r.queue[0]
			delete(r.byName, entry.name)
			entry.name, entry.count = name, 0
			r.byName[name] = entry
		}
		entry.score += count
		entry.count += count
		heap.Fix(&r.queue, entry.index)
	}
}

func (r rankTotals) top() []model.Ranking {
	counts := make(map[string]uint64, len(r.byName))
	for name, entry := range r.byName {
		counts[name] = entry.count
	}
	return model.TopRankings(counts, rankingSize)
}

type rankQueue []*rankTotal

func (q rankQueue) Len() int { return len(q) }

func (q rankQueue) Less(i, j int) bool {
	if q[i].score == q[j].score {
		return q[i].name > q[j].name
	}
	return q[i].score < q[j].score
}

func (q rankQueue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].index, q[j].index = i, j
}

func (q *rankQueue) Push(value any) {
	entry := value.(*rankTotal)
	entry.index = len(*q)
	*q = append(*q, entry)
}

func (q *rankQueue) Pop() any {
	last := len(*q) - 1
	entry := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	return entry
}
