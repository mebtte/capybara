// Package rulesync 在 WebDAV 和 OpenWrt 自定义分流规则之间同步.
package rulesync

import (
	"slices"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

type item struct {
	ID string `json:"id"`
	Entry
}

type Entry struct {
	DNSRule      dnsrules.Rule         `json:"dnsRule,omitzero"`
	Subscription dnsrules.Subscription `json:"subscription,omitzero"`
	Value        string                `json:"value,omitempty"`
	Mode         string                `json:"mode,omitempty"`
	Remark       string                `json:"remark,omitempty"`
	Name         string                `json:"name,omitempty"`
	IP           string                `json:"ip,omitempty"`
}

type Conflict struct {
	ID     string         `json:"id"`
	Base   *ConflictEntry `json:"base,omitempty"`
	Local  *ConflictEntry `json:"local,omitempty"`
	Remote *ConflictEntry `json:"remote,omitempty"`
}

// 顺序作为独立的冲突项展示, 各订阅的内容仍逐条合并.
type ConflictEntry struct {
	Entry
	Order []FeedPosition `json:"order,omitempty"`
}

func entry(r item) *ConflictEntry {
	if r.ID == "" {
		return nil
	}
	return &ConflictEntry{Entry: r.Entry}
}

func index(rows []item) map[string]item {
	m := make(map[string]item, len(rows))
	for _, row := range rows {
		m[row.ID] = row
	}
	return m
}

type resolution struct {
	choices   map[string]string
	conflicts []Conflict
}

func (r *resolution) chooseRemote(c Conflict) bool {
	r.conflicts = append(r.conflicts, c)
	return r.choices[c.ID] == "remote"
}

// 两端独立新增同一地址时统一使用远端 ID. 已有记录改名时保留各自身份.
func alignAdded(base map[string]item, local, remote []item) []item {
	l, r := index(local), index(remote)
	byValue := map[string]string{}
	for _, v := range remote {
		if base[v.ID].ID == "" && l[v.ID].ID == "" {
			byValue[v.Value] = v.ID
		}
	}
	out := slices.Clone(local)
	for i, v := range out {
		if id := byValue[v.Value]; id != "" && base[v.ID].ID == "" && r[v.ID].ID == "" {
			out[i].ID = id
		}
	}
	return out
}

// 对每个稳定 ID 比较三份快照. 零值代表该端没有此条目, 因而可以区分删除与新增.
func (j Job) merge(base, local, remote []item, choices map[string]string, review bool) ([]item, []Conflict, error) {
	b := index(base)
	if !j.hosts && !j.feeds {
		local = alignAdded(b, local, remote)
	}
	l, r := index(local), index(remote)
	ids := []string{}
	selected := map[string]item{}
	manual := map[string]bool{}
	byValue := map[string]string{}
	// 两个不同的旧 ID 可能被改成同一地址. 让两条记录一起进入核对, 保留双方的原地址.
	check := func(row item) {
		if row.Value == "" {
			return
		}
		if other := byValue[row.Value]; other != "" && other != row.ID {
			manual[row.ID], manual[other] = true, true
		}
		byValue[row.Value] = row.ID
	}
	for _, row := range slices.Concat(local, remote) {
		id := row.ID
		if _, seen := selected[id]; seen {
			continue
		}
		ids = append(ids, id)
		switch {
		case l[id] == r[id], !review && r[id] == b[id]:
			selected[id] = l[id]
		case !review && l[id] == b[id]:
			selected[id] = r[id]
		default:
			manual[id] = true
			selected[id] = l[id]
			check(r[id])
		}
		check(selected[id])
	}
	result := resolution{choices: choices}
	if j.feeds {
		ids = result.feedOrder(base, local, remote, review)
	}
	out := []item{}
	for _, id := range ids {
		next := selected[id]
		if manual[id] {
			next = l[id]
			key := openwrt.Revision([]item{b[id], l[id], r[id]})
			if result.chooseRemote(Conflict{key, entry(b[id]), entry(l[id]), entry(r[id])}) {
				next = r[id]
			}
		}
		if next.ID != "" {
			out = append(out, next)
		}
	}
	if len(choices) > 0 {
		if len(choices) != len(result.conflicts) {
			return nil, nil, ErrChanged
		}
		for _, conflict := range result.conflicts {
			if v := choices[conflict.ID]; v != "local" && v != "remote" {
				return nil, nil, ErrChanged
			}
		}
	} else if len(result.conflicts) > 0 {
		return nil, result.conflicts, nil
	}
	if err := j.validate(out); err != nil {
		return nil, nil, err
	}
	if j.feeds || j.hosts {
		return out, nil, nil
	}
	// 本机以直连, 代理两个列表保存. 同一组内的顺序只影响展示.
	slices.SortStableFunc(out, func(a, b item) int {
		if a.Mode == b.Mode {
			return 0
		}
		if a.Mode == "direct" {
			return -1
		}
		return 1
	})
	return out, nil, nil
}

func (j Job) equalRules(a, b []item) bool {
	// 订阅在数组中的位置决定匹配优先级, 写入核验和中断恢复也须核对顺序.
	if j.feeds {
		return slices.Equal(a, b)
	}
	if len(a) != len(b) {
		return false
	}
	m := index(b)
	for _, row := range a {
		if m[row.ID] != row {
			return false
		}
	}
	return true
}
