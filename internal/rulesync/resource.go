package rulesync

import (
	"context"

	"capybara/internal/dnsconfig"
	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

type taskScheduler interface {
	TaskBackupSchedule(context.Context) (openwrt.RuleSyncSchedule, error)
	TaskBackupEnabled() (bool, error)
}

type feedScheduler interface {
	SubscriptionSyncSchedule(context.Context) (openwrt.RuleSyncSchedule, error)
	SubscriptionSyncEnabled() (bool, error)
}

type outletScheduler interface {
	ProxyOutletSyncSchedule(context.Context) (openwrt.RuleSyncSchedule, error)
	ProxyOutletSyncEnabled() (bool, error)
}

func (m *Manager) BindDNS(d *dnsconfig.Manager) { m.dns = d }

// 同一个资源标识贯穿计划, 本机快照和远端文件.
func (m *Manager) Job(r webdav.Resource) Job { return Job{Manager: m, resource: r} }
func (j Job) Resource() webdav.Resource      { return j.resource }

func (j Job) extended() bool {
	return (j.resource == webdav.Hosts || j.resource == webdav.Subscriptions) && j.Manager != nil && j.dns != nil
}

func (m *Manager) jobs() []Job {
	list := []Job{m.For(false), m.For(true)}
	if m.outlets != nil {
		list = append(list, m.Job(webdav.ProxyOutlets))
	}
	if m.dns != nil {
		list = append(list, m.Job(webdav.Subscriptions))
	}
	if m.tasks != nil {
		list = append(list, m.Job(webdav.Tasks))
	}
	return list
}

func (j Job) schedule(ctx context.Context) (openwrt.RuleSyncSchedule, error) {
	switch j.resource {
	case webdav.ProxyOutlets:
		if s, ok := j.device.(outletScheduler); ok && j.outlets != nil {
			return s.ProxyOutletSyncSchedule(ctx)
		}
	case webdav.Tasks:
		if s, ok := j.device.(taskScheduler); ok && j.tasks != nil {
			return s.TaskBackupSchedule(ctx)
		}
	case webdav.Subscriptions:
		if s, ok := j.device.(feedScheduler); ok && j.extended() {
			return s.SubscriptionSyncSchedule(ctx)
		}
	case webdav.ProxyRules, webdav.Hosts:
		return j.device.RuleSyncSchedule(ctx, j.resource == webdav.Hosts)
	}
	return openwrt.RuleSyncSchedule{}, ErrStorage
}

func (j Job) enabled() (bool, error) {
	switch j.resource {
	case webdav.ProxyOutlets:
		if s, ok := j.device.(outletScheduler); ok && j.outlets != nil {
			return s.ProxyOutletSyncEnabled()
		}
	case webdav.Tasks:
		if s, ok := j.device.(taskScheduler); ok && j.tasks != nil {
			return s.TaskBackupEnabled()
		}
	case webdav.Subscriptions:
		if s, ok := j.device.(feedScheduler); ok && j.extended() {
			return s.SubscriptionSyncEnabled()
		}
	case webdav.ProxyRules, webdav.Hosts:
		return j.device.RuleSyncEnabled(j.resource == webdav.Hosts)
	}
	return false, ErrStorage
}

// 命令来自服务端固定映射. 保存周期与切换开关共用同一份任务表版本和恢复流程.
var scheduleCommands = [...]string{
	webdav.ProxyRules: "sync-rules", webdav.Hosts: "sync-hosts",
	webdav.Subscriptions: "sync-dns-subscriptions", webdav.Tasks: "backup-tasks",
	webdav.ProxyOutlets: "sync-proxy-outlets",
}

func (j Job) setSchedule(ctx context.Context, on bool, plan openwrt.SyncPlan, rev string) error {
	if j.resource == webdav.Tasks {
		j.taskSettings.Lock()
		defer j.taskSettings.Unlock()
	}
	return j.device.SetSyncPlan(ctx, scheduleCommands[j.Resource()], on, plan, rev)
}
