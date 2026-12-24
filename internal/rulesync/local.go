package rulesync

import (
	"context"
	"errors"
	"strings"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

// 域名映射以规范域名和地址族区分. 同名的 A 和 AAAA 独立参与合并.
func hostItem(h openwrt.Host) item {
	return item{ID: openwrt.Revision([]any{h.Name, strings.Contains(h.IP, ":")}), Entry: Entry{Name: h.Name, IP: h.IP}}
}

func hostsOf(rows []item) []openwrt.Host {
	result := make([]openwrt.Host, len(rows))
	for i, v := range rows {
		result[i] = openwrt.Host{Name: v.Name, IP: v.IP}
	}
	return result
}

func rulesOf(rows []item) []proxy.SyncRule {
	result := make([]proxy.SyncRule, len(rows))
	for i, v := range rows {
		result[i] = proxy.SyncRule{ID: v.ID, RuleEntry: proxy.RuleEntry{Value: v.Value, Mode: v.Mode, Remark: v.Remark}}
	}
	return result
}

func (j Job) validate(rows []item) error {
	if j.resource == webdav.ProxyOutlets {
		return validateOutlets(rows)
	}
	if j.extended() {
		return j.validateDNS(rows)
	}
	if rows == nil {
		return errFormat
	}
	if j.resource == webdav.Hosts {
		hosts, err := openwrt.NormalizeHosts(hostsOf(rows))
		if err != nil {
			return errors.New("请检查域名映射格式、重复地址族及 256 条上限")
		}
		for i, h := range hosts {
			if rows[i] != hostItem(h) {
				return errFormat
			}
		}
		return nil
	}
	for _, v := range rows {
		// 分流规则与代理出口共用代理配置, 各自的同步快照只允许对应字段.
		if v.Sub != nil || v.Group != nil || v.Entry != (Entry{Value: v.Value, Mode: v.Mode, Remark: v.Remark}) {
			return errFormat
		}
	}
	if proxy.ValidateSyncRules(rulesOf(rows)) != nil {
		return errors.New("请检查规则 ID、地址、分流方式、备注及 512 条上限")
	}
	return nil
}

func (j Job) local(ctx context.Context, history *saved) ([]item, string, error) {
	if j.resource == webdav.ProxyOutlets {
		return j.localOutlets()
	}
	if j.extended() {
		return j.localDNS(ctx, history)
	}
	if j.resource == webdav.Hosts {
		raw, err := j.device.Hosts(ctx)
		if err != nil {
			return nil, "", errHosts
		}
		hosts, err := openwrt.NormalizeHosts(raw)
		if err != nil {
			return nil, "", errHosts
		}
		rows := make([]item, len(hosts))
		for i, h := range hosts {
			rows[i] = hostItem(h)
		}
		return rows, openwrt.HostsRevision(raw), nil
	}
	rules, err := j.rules.ReadRules()
	if err != nil {
		return nil, "", err
	}
	// 已保存的空数组与本机配置文件丢失是两种情况. 仅首次启用时允许从空配置开始.
	if rules == nil {
		return nil, openwrt.Revision([]proxy.SyncRule{}), nil
	}
	rows := make([]item, len(rules))
	for i, v := range rules {
		rows[i] = item{ID: v.ID, Entry: Entry{Mode: v.Mode, Value: v.Value, Remark: v.Remark}}
	}
	return rows, openwrt.Revision(rules), nil
}

var errHosts = errors.New("请检查本机域名映射及 dnsmasq 服务")

func (j Job) apply(ctx context.Context, revision string, rows []item) error {
	if j.resource == webdav.ProxyOutlets {
		return j.applyOutlets(ctx, revision, rows)
	}
	if j.extended() {
		return j.applyDNS(ctx, revision, rows)
	}
	if j.resource != webdav.Hosts {
		err := j.rules.ApplyRules(ctx, revision, rulesOf(rows))
		if errors.Is(err, proxy.ErrChanged) {
			return ErrChanged
		}
		if err != nil {
			return errors.New("本机分流规则应用失败, 请检查代理状态后重试")
		}
		return nil
	}
	switch err := j.device.SetHosts(ctx, revision, hostsOf(rows)); {
	case err == nil:
		return nil
	case errors.Is(err, openwrt.ErrHostsChanged):
		return ErrChanged
	case errors.Is(err, openwrt.ErrHostConflict):
		return errors.New("域名与路由器已有记录冲突, 请核对后同步")
	case errors.Is(err, openwrt.ErrHostsPending):
		return errors.New("请先处理 DHCP 暂存的修改")
	default:
		return errHosts
	}
}
