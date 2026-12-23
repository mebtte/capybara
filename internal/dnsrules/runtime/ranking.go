package runtime

import (
	"cmp"
	"container/heap"
	"net/netip"
	"slices"

	"capybara/internal/dnsstats/model"
)

const (
	maxDomains = 2048
	maxDevices = 512
	topCount   = 20
)

type rankings struct {
	domains candidates[string]
	devices candidates[netip.Addr]
}

type candidate[K comparable] struct {
	key          K
	score, count uint64
	index        int
}

// Space-Saving 的最小堆只决定候选的保留顺序. 展示次数仅计入该候选入表后的实际命中.
type candidates[K comparable] struct {
	byKey map[K]*candidate[K]
	queue candidateHeap[K]
}

func (c *candidates[K]) add(key K, limit int) {
	if c.byKey == nil {
		c.byKey = make(map[K]*candidate[K])
	}
	entry := c.byKey[key]
	if entry == nil {
		if len(c.queue) < limit {
			entry = &candidate[K]{key: key, score: 1, count: 1}
			c.byKey[key] = entry
			heap.Push(&c.queue, entry)
			return
		}
		entry = c.queue[0]
		delete(c.byKey, entry.key)
		entry.key, entry.count = key, 0
		c.byKey[key] = entry
	}
	entry.count++
	entry.score++
	heap.Fix(&c.queue, entry.index)
}

func (c *candidates[K]) copy() map[K]uint64 {
	out := make(map[K]uint64, len(c.byKey))
	for key, item := range c.byKey {
		out[key] = item.count
	}
	return out
}

// 聚合锁释放后再格式化地址和排序. 同频时以名称排序, 便于连续查看.
func top[K comparable](counts map[K]uint64, display func(K) string) []model.Ranking {
	rows := make([]model.Ranking, 0, len(counts))
	for k, n := range counts {
		rows = append(rows, model.Ranking{Name: display(k), Count: n})
	}
	slices.SortFunc(rows, func(a, b model.Ranking) int {
		if a.Count == b.Count {
			return cmp.Compare(a.Name, b.Name)
		}
		return cmp.Compare(b.Count, a.Count)
	})
	return rows[:min(len(rows), topCount)]
}

type candidateHeap[K comparable] []*candidate[K]

func (h candidateHeap[K]) Len() int           { return len(h) }
func (h candidateHeap[K]) Less(i, j int) bool { return h[i].score < h[j].score }
func (h candidateHeap[K]) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}
func (h *candidateHeap[K]) Push(x any) {
	item := x.(*candidate[K])
	item.index = len(*h)
	*h = append(*h, item)
}
func (h *candidateHeap[K]) Pop() any {
	n := len(*h) - 1
	item := (*h)[n]
	(*h)[n] = nil
	*h = (*h)[:n]
	return item
}
