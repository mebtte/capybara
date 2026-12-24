package rulesync

import (
	"context"
	"errors"
	"slices"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

type outletStore interface {
	ReadOutlets() (proxy.SyncOutlets, error)
	ApplyOutlets(context.Context, string, proxy.SyncOutlets) error
}

// 订阅和分组在同一份快照中按各自的展示顺序排列, 使组成员始终指向同一版本的订阅.
func outletRows(data proxy.SyncOutlets) []item {
	rows := make([]item, 0, len(data.Subscriptions)+len(data.Groups))
	for i, sub := range data.Subscriptions {
		rows = append(rows, item{ID: sub.ID, Sub: &data.Subscriptions[i]})
	}
	for i, group := range data.Groups {
		rows = append(rows, item{ID: group.ID, Group: &data.Groups[i]})
	}
	return rows
}

func outletValues(rows []item) proxy.SyncOutlets {
	data := proxy.SyncOutlets{Subscriptions: []proxy.SyncSubscription{}, Groups: []proxy.SyncGroup{}}
	for _, row := range rows {
		if row.Sub != nil {
			data.Subscriptions = append(data.Subscriptions, *row.Sub)
		}
		if row.Group != nil {
			data.Groups = append(data.Groups, *row.Group)
		}
	}
	return data
}

// 每次解码会产生新的指针. 只有内容相同且组内故障转移顺序一致才视作同一条记录.
func sameItem(a, b item) bool {
	if a == b {
		return true
	}
	if a.ID != b.ID || a.Entry != b.Entry {
		return false
	}
	if a.Sub != nil && b.Sub != nil && a.Group == nil && b.Group == nil {
		return *a.Sub == *b.Sub
	}
	if x, y := a.Group, b.Group; x != nil && y != nil && a.Sub == nil && b.Sub == nil {
		return x.ID == y.ID && x.Name == y.Name && x.Strategy == y.Strategy && slices.Equal(x.Members, y.Members)
	}
	return false
}

func validateOutlets(rows []item) error {
	data := outletValues(rows)
	if rows == nil || !slices.EqualFunc(rows, outletRows(data), sameItem) {
		return errFormat
	}
	if proxy.ValidateSyncOutlets(data) != nil {
		return errors.New("请核对代理订阅与分组的名称, 数量, 地址和成员引用")
	}
	return nil
}

func (j Job) localOutlets() ([]item, string, error) {
	data, err := j.outlets.ReadOutlets()
	if err != nil {
		return nil, "", errors.New("请检查本机代理配置及待恢复的变更")
	}
	if data.Subscriptions == nil && data.Groups == nil {
		return nil, openwrt.Revision(outletValues(nil)), nil
	}
	return outletRows(data), openwrt.Revision(data), nil
}

func (j Job) applyOutlets(ctx context.Context, revision string, rows []item) error {
	err := j.outlets.ApplyOutlets(ctx, revision, outletValues(rows))
	switch {
	case err == nil:
		return nil
	case errors.Is(err, proxy.ErrChanged):
		return ErrChanged
	case errors.Is(err, proxy.ErrReferenced):
		return errors.New("本机仍在使用待删除的代理出口, 请先核对设备, DoH, 域名订阅和更新出口")
	case errors.Is(err, proxy.ErrConflict):
		return proxy.ErrConflict
	default:
		return errors.New("应用代理订阅与分组失败, 请检查代理配置和服务状态")
	}
}
