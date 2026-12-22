package proxy

type outlet interface{ outletID() string }

func (g Group) outletID() string        { return g.ID }
func (s Subscription) outletID() string { return s.ID }

// 首次排序前按创建顺序展示. 订阅和分组分别按自己的 ID 列表核对版本.
func outletIDs[T outlet](items []T, order []string) []string {
	if order != nil {
		return order
	}
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.outletID()
	}
	return ids
}

// 标签顺序必须恰好包含每个出口一次. 只重排展示用的副本, 保留 Mihomo 模板的原始顺序.
func orderedOutlets[T outlet](items []T, ids []string) []T {
	if len(ids) != len(items) {
		return nil
	}
	index := make(map[string]int, len(ids))
	for i, item := range items {
		index[item.outletID()] = i
	}
	ordered := make([]T, len(ids))
	for i, id := range ids {
		j, ok := index[id]
		if !ok {
			return nil
		}
		ordered[i] = items[j]
		delete(index, id)
	}
	return ordered
}
