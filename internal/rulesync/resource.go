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
	SetTaskBackupSchedule(context.Context, bool, string) error
}

type feedScheduler interface {
	SubscriptionSyncSchedule(context.Context) (openwrt.RuleSyncSchedule, error)
	SubscriptionSyncEnabled() (bool, error)
	SetSubscriptionSyncSchedule(context.Context, bool, string) error
}

func (m *Manager) BindDNS(d *dnsconfig.Manager) { m.dns = d }
func (m *Manager) Job(r webdav.Resource) Job {
	return Job{Manager: m, hosts: r == webdav.Hosts, feeds: r == webdav.Subscriptions, backup: r == webdav.Tasks}
}
func (j Job) Resource() webdav.Resource {
	if j.backup {
		return webdav.Tasks
	}
	if j.feeds {
		return webdav.Subscriptions
	}
	if j.hosts {
		return webdav.Hosts
	}
	return webdav.ProxyRules
}
func (j Job) extended() bool { return (j.hosts || j.feeds) && j.Manager != nil && j.dns != nil }
func (m *Manager) jobs() []Job {
	list := []Job{m.For(false), m.For(true)}
	if m.dns != nil {
		list = append(list, m.Job(webdav.Subscriptions))
	}
	if m.tasks != nil {
		list = append(list, m.Job(webdav.Tasks))
	}
	return list
}
func (j Job) schedule(ctx context.Context) (openwrt.RuleSyncSchedule, error) {
	if j.backup {
		if s, ok := j.device.(taskScheduler); ok && j.tasks != nil {
			return s.TaskBackupSchedule(ctx)
		}
		return openwrt.RuleSyncSchedule{}, ErrStorage
	}
	if j.feeds {
		if s, ok := j.device.(feedScheduler); ok && j.extended() {
			return s.SubscriptionSyncSchedule(ctx)
		}
		return openwrt.RuleSyncSchedule{}, ErrStorage
	}
	return j.device.RuleSyncSchedule(ctx, j.hosts)
}
func (j Job) enabled() (bool, error) {
	if j.backup {
		if s, ok := j.device.(taskScheduler); ok && j.tasks != nil {
			return s.TaskBackupEnabled()
		}
		return false, ErrStorage
	}
	if j.feeds {
		if s, ok := j.device.(feedScheduler); ok && j.extended() {
			return s.SubscriptionSyncEnabled()
		}
		return false, ErrStorage
	}
	return j.device.RuleSyncEnabled(j.hosts)
}
func (j Job) setSchedule(ctx context.Context, on bool, rev string) error {
	if j.backup {
		j.taskSettings.Lock()
		defer j.taskSettings.Unlock()
		if s, ok := j.device.(taskScheduler); ok && j.tasks != nil {
			return s.SetTaskBackupSchedule(ctx, on, rev)
		}
		return ErrStorage
	}
	if j.feeds {
		if s, ok := j.device.(feedScheduler); ok && j.extended() {
			return s.SetSubscriptionSyncSchedule(ctx, on, rev)
		}
		return ErrStorage
	}
	return j.device.SetRuleSyncSchedule(ctx, j.hosts, on, rev)
}
