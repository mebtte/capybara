package rulesync

import (
	"strings"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

// 冲突只展示地址版本, 避免在状态接口和冲突对话框中回显密码和令牌.
type subscriptionPreview struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	AutoUpdate      bool   `json:"autoUpdate"`
	UpdateHours     int    `json:"updateHours"`
	AddressRevision string `json:"addressRevision"`
}

type memberPreview struct {
	proxy.Member
	SubscriptionName string `json:"subscriptionName"`
}

type groupPreview struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Strategy string          `json:"strategy"`
	Members  []memberPreview `json:"members"`
}

func outletPreview(row item, side map[string]item) *ConflictEntry {
	if sub := row.Sub; sub != nil {
		return &ConflictEntry{ProxySubscription: &subscriptionPreview{
			ID: sub.ID, Name: sub.Name, AutoUpdate: sub.AutoUpdate, UpdateHours: sub.UpdateHours,
			AddressRevision: openwrt.Revision(sub.URL),
		}}
	}
	g := row.Group
	members := make([]memberPreview, len(g.Members))
	for i, m := range g.Members {
		members[i] = memberPreview{m, side[m.Subscription].displayName()}
	}
	return &ConflictEntry{ProxyGroup: &groupPreview{g.ID, g.Name, g.Strategy, members}}
}

func (row item) displayName() string {
	if row.Sub != nil {
		return row.Sub.Name
	}
	if row.Group != nil {
		return row.Group.Name
	}
	return row.Subscription.Name
}

// 两种标签分别排序. 分组内的节点顺序属于该分组的配置, 随策略一起确认.
func (r *resolution) outletOrder(base, local, remote []item, review bool) []string {
	split := func(rows []item) ([]item, []item) {
		i := 0
		for i < len(rows) && rows[i].Sub != nil {
			i++
		}
		return rows[:i], rows[i:]
	}
	bs, bg := split(base)
	ls, lg := split(local)
	rs, rg := split(remote)
	return append(r.feedOrder(bs, ls, rs, review), r.feedOrder(bg, lg, rg, review)...)
}

// 两端各自合法的修改合并后可能重名, 或一端新增分组而另一端删除其订阅.
// 将相关条目一起交给用户选择. 每增加一个待确认项, 再检查它的另一个候选值.
func markOutletConflicts(selected map[string]item, manual map[string]bool, local, remote map[string]item) {
	for {
		before := len(manual)
		var candidates []item
		for id, row := range selected {
			if manual[id] {
				candidates = append(candidates, local[id], remote[id])
			} else {
				candidates = append(candidates, row)
			}
		}
		for i, row := range candidates {
			if row.ID == "" {
				continue
			}
			for _, other := range candidates[:i] {
				if other.ID != "" && row.ID != other.ID && strings.EqualFold(row.displayName(), other.displayName()) {
					manual[row.ID], manual[other.ID] = true, true
				}
			}
			if row.Group != nil {
				for _, member := range row.Group.Members {
					id := member.Subscription
					if selected[id].ID == "" || manual[id] && (local[id].ID == "" || remote[id].ID == "") {
						manual[row.ID], manual[id] = true, true
					}
				}
			}
		}
		if len(manual) == before {
			return
		}
	}
}
