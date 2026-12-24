package rulesync

import (
	"context"
	"errors"
	"slices"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

// 同名同范围作为一个编辑单位, 将 IP 改为拦截或放行时同时核对两个地址族.
func dnsRows(rules []dnsrules.Rule) []item {
	rows := make([]item, 0, len(rules))
	for _, r := range rules {
		rows = append(rows, item{ID: openwrt.Revision([]string{r.Name, r.Match}), Entry: Entry{DNSRule: r}})
	}
	return rows
}
func dnsValues(rows []item) []dnsrules.Rule {
	list := make([]dnsrules.Rule, 0, len(rows))
	for _, r := range rows {
		list = append(list, r.DNSRule)
	}
	return list
}
func feedRows(list []dnsrules.Subscription) []item {
	rows := make([]item, 0, len(list))
	for _, s := range list {
		rows = append(rows, item{ID: s.ID, Entry: Entry{Subscription: s}})
	}
	return rows
}
func feedValues(rows []item) []dnsrules.Subscription {
	list := make([]dnsrules.Subscription, 0, len(rows))
	for _, r := range rows {
		list = append(list, r.Subscription)
	}
	return list
}

// 首次升级同时转换本机合并基线和远端 v1 文件, 保留其他设备已经传播的删除.
func upgradeHosts(rows []item) []item {
	if len(rows) == 0 || rows[0].DNSRule.Name != "" {
		return rows
	}
	for _, row := range rows {
		if row != hostItem(openwrt.Host{Name: row.Name, IP: row.IP}) {
			return rows
		}
	}
	hosts, err := openwrt.NormalizeHosts(hostsOf(rows))
	if err != nil {
		return rows
	}
	return dnsRows(dnsconfig.WithHosts(nil, hosts))
}

func (j Job) validateDNS(rows []item) error {
	if rows == nil {
		return errFormat
	}
	if j.resource == webdav.Subscriptions {
		list := feedValues(rows)
		if !slices.Equal(feedRows(list), rows) || !slices.Equal(list, dnsconfig.Custom(list)) || dnsconfig.ValidateSubscriptions(list) != nil {
			return errFormat
		}
	} else {
		list, err := dnsrules.NormalizeRules(dnsValues(rows))
		if err != nil || !slices.Equal(rows, dnsRows(list)) {
			return errFormat
		}
	}
	return nil
}

// 旧版精确映射可由 UCI 完整读取. 曾同步过备注或高级规则时, 文件缺失需先恢复,
// 避免把配置丢失当成用户逐条删除.
func needsDNSConfig(rows []item) bool {
	for _, row := range rows {
		r := row.DNSRule
		if r.Action != "map" || r.Match != "exact" || !r.Enabled || r.Remark != "" {
			return true
		}
	}
	return false
}

func (j Job) localDNS(ctx context.Context, history *saved) ([]item, string, error) {
	s, err := j.dns.State(ctx)
	if err != nil || s.Error != "" {
		return nil, "", errHosts
	}
	if j.resource == webdav.Subscriptions {
		list := []dnsrules.Subscription{}
		for _, f := range s.Subscriptions {
			list = append(list, f.Subscription)
		}
		list = dnsconfig.Custom(list)
		if s.Absent {
			return nil, openwrt.Revision(list), nil
		}
		return feedRows(list), openwrt.Revision(list), nil
	}
	if s.Absent && (needsDNSConfig(history.Base) || needsDNSConfig(history.Upload)) {
		return nil, "", errors.New("本机域名规则配置文件缺失, 请恢复后同步")
	}
	return dnsRows(s.Rules), s.Revision, nil
}
func (j Job) applyDNS(ctx context.Context, revision string, rows []item) error {
	var err error
	if j.resource == webdav.Subscriptions {
		err = j.dns.SyncSubscriptions(ctx, revision, feedValues(rows))
	} else {
		err = j.dns.SetRules(ctx, revision, dnsValues(rows))
	}
	if errors.Is(err, dnsconfig.ErrChanged) {
		return ErrChanged
	}
	if err != nil {
		return errors.New("应用域名规则失败, 请核对本地配置与服务状态")
	}
	return nil
}
