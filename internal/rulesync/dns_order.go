package rulesync

import (
	"slices"

	"capybara/internal/openwrt"
)

type FeedPosition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// 只比较两边共有的 ID, 添加, 删除或改名均与拖动顺序独立合并.
func (r *resolution) feedOrder(base, local, remote []item, review bool) []string {
	localIDs, remoteIDs := index(local), index(remote)
	common := func(rows []item) []FeedPosition {
		var order []FeedPosition
		for _, row := range rows {
			if localIDs[row.ID].ID != "" && remoteIDs[row.ID].ID != "" {
				order = append(order, FeedPosition{row.ID, row.Subscription.Name})
			}
		}
		return order
	}
	b, left, right := common(base), common(local), common(remote)
	same := func(a, b []FeedPosition) bool {
		return slices.EqualFunc(a, b, func(x, y FeedPosition) bool { return x.ID == y.ID })
	}
	switch {
	case same(left, right), !review && same(left, b):
		return insertFeeds(remote, local)
	case !review && same(right, b):
		return insertFeeds(local, remote)
	}
	c := Conflict{Local: &ConflictEntry{Order: left}, Remote: &ConflictEntry{Order: right}}
	if len(b) > 0 {
		c.Base = &ConflictEntry{Order: b}
	}
	c.ID = openwrt.Revision(c)
	if r.chooseRemote(c) {
		return insertFeeds(remote, local)
	}
	return insertFeeds(local, remote)
}

// 另一端独有的条目插到其后第一个共同条目前, 末尾新建的订阅仍放末尾.
// 两边共同项顺序一致且在同一位置都有新增时, 已在远端发布的订阅排在前面.
func insertFeeds(primary, other []item) []string {
	exists := index(primary)
	before := map[string][]string{}
	var pending []string
	for _, row := range other {
		if _, found := exists[row.ID]; found {
			before[row.ID], pending = pending, nil
		} else {
			pending = append(pending, row.ID)
		}
	}
	ids := make([]string, 0, len(primary)+len(other))
	for _, row := range primary {
		ids = append(ids, before[row.ID]...)
		ids = append(ids, row.ID)
	}
	return append(ids, pending...)
}
