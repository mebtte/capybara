package server

import (
	"cmp"
	"context"
	"errors"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/update"
)

type recoveryKind uint8

const (
	recoverReboot recoveryKind = iota
	recoverZone
	recoverWiFi
	recoverLimits
	recoverArchive
	recoverUpdate
	recoverInstallation
	recoverDeviceName
	recoverDeviceIP
	recoverDeviceCleanup
	recoverProxy
	recoverTasks
	recoverDoH
	recoverSync
	recoverDNS
	recoverStatusHistory
	recoveryCount
)

var recoveryNames = [recoveryCount]string{
	recoverWiFi: "wifi", recoverZone: "timezone",
	recoverLimits: "limits", recoverReboot: "reboot", recoverArchive: "archive",
	recoverUpdate: "update", recoverInstallation: "installation",
	recoverDeviceName:    "device-hostname",
	recoverDeviceIP:      "device-ip",
	recoverDeviceCleanup: "device-cleanup",
	recoverProxy:         "proxy",
	recoverTasks:         "tasks",
	recoverDoH:           "doh",
	recoverSync:          "rules-sync",
	recoverDNS:           "dns-rules",
	recoverStatusHistory: "status-history",
}

func (id recoveryKind) mode() activityMode {
	if id == recoverReboot || id == recoverUpdate || id == recoverInstallation {
		return exclusiveChange
	}
	return sharedChange
}

func (a *api) scheduleWiFiRecovery() {
	if a.runtime.RetryWiFi != nil {
		a.scheduleRecovery(recoverWiFi)
	}
}

func (a *api) checkWiFiRecovery() {
	if a.runtime.WiFiRecoveryStatus == nil || a.runtime.WiFiRecoveryStatus() == openwrt.WiFiRetry {
		a.scheduleWiFiRecovery()
	}
}

// 每次重试都重新读取所属系统的恢复记录, 由原有的校验与回滚操作决定如何收尾.
func (a *api) retryRecovery(ctx context.Context, id recoveryKind) bool {
	switch id {
	case recoverWiFi:
		return a.runtime.RetryWiFi != nil && a.runtime.RetryWiFi(ctx)
	case recoverZone:
		return a.recoverTimezone(ctx)
	case recoverLimits:
		return a.refreshDeviceLimits(ctx)
	case recoverDeviceName:
		return a.recoverDeviceName(ctx)
	case recoverDeviceIP:
		return a.recoverDeviceIP(ctx)
	case recoverDeviceCleanup:
		return a.recoverDeviceCleanups(ctx)
	case recoverTasks:
		retry := a.recoverTasks(ctx)
		if !retry && !a.tasksBlocked.Load() && a.dav != nil {
			// 本机任务事务恢复后再检查本轮提交的远程删除记录.
			a.scheduleRecovery(recoverSync)
		}
		return retry
	case recoverProxy:
		return a.recoverProxy(ctx)
	case recoverDNS:
		return a.recoverDNS(ctx)
	case recoverSync:
		return a.recoverSync(ctx, false)
	case recoverDoH:
		return a.recoverDoH(ctx)
	case recoverReboot:
		return a.upgradeRebootGuard(ctx)
	case recoverArchive:
		return a.retryArchive(ctx)
	case recoverStatusHistory:
		return a.recoverStatusHistory(ctx)
	case recoverUpdate:
		return a.cleanupUpdate(ctx, true)
	case recoverInstallation:
		return a.migrateInstallation(ctx, true)
	}
	return false
}

func (a *api) deviceNameResult(err error) {
	// 写入前也会处理旧记录. 已暂停的任务由调度器再核对一次最终状态.
	if errors.Is(err, openwrt.ErrDeviceHostnameRecovery) || a.deviceNameBlocked.Load() {
		a.scheduleRecovery(recoverDeviceName)
	}
}

func (a *api) recoverDeviceName(ctx context.Context) bool {
	err := a.router.RecoverDeviceHostname(ctx)
	blocked := errors.Is(err, openwrt.ErrDeviceHostnameBlocked)
	if !a.deviceNameBlocked.Swap(blocked) && blocked {
		diagnostics.Warn(ctx, "devices.hostname_recovery", "skipped", diagnostics.Reason("conflict"))
	}
	return err != nil && !blocked
}

// 固定 IP 和主机名各自核对恢复记录. 有外部冲突时, 等待用户处理后手动重试.
func (a *api) recoverDeviceIP(ctx context.Context) bool {
	err := a.router.RecoverDeviceIP(ctx)
	blocked := errors.Is(err, openwrt.ErrDeviceIPBlocked)
	if !a.deviceIPBlocked.Swap(blocked) && blocked {
		diagnostics.Warn(ctx, "devices.ip_recovery", "skipped", diagnostics.Reason("conflict"))
	}
	return err != nil && !blocked
}

func (a *api) cleanupUpdate(ctx context.Context, retry bool) bool {
	if a.runtime.FinishUpdate == nil {
		return false
	}
	err := a.runtime.FinishUpdate()
	blocked := errors.Is(err, update.ErrCleanupConflict)
	wasBlocked := a.updateBlocked.Swap(blocked)
	switch {
	case blocked && !wasBlocked:
		diagnostics.Warn(ctx, "service.cleanup", "skipped", diagnostics.Reason("conflict"))
	case err != nil && (!retry || wasBlocked) && !blocked:
		diagnostics.Warn(ctx, "service.cleanup", "retry", diagnostics.Reason("storage"))
	case err == nil && retry:
		diagnostics.Info(ctx, "service.cleanup", "recovered")
	}
	// 更新记录引用旧路径. 清理成功后在同一把独占锁内首次迁移, 后续重试独立调度.
	if err == nil && a.migrateInstallation(ctx, retry) {
		a.scheduleRecovery(recoverInstallation)
	}
	return err != nil && !blocked
}

func (a *api) migrateInstallation(ctx context.Context, retry bool) bool {
	if a.runtime.MigrateInstallation == nil {
		return false
	}
	err := a.runtime.MigrateInstallation(ctx)
	// 原因和路径作为同一份快照发布. 重查时仅记录新增或变化的冲突代码.
	issue := openwrt.MigrationProblem(err)
	previous := a.migrationIssue.Swap(issue)
	if err == nil && (retry || previous != nil) {
		// 安装恢复可能刚刚接通原服务目录. 重新处理此前因布局冲突暂停的服务.
		for id, blocked := range map[recoveryKind]bool{
			recoverDoH: a.dohBlocked.Load(), recoverProxy: a.proxyBlocked.Load(),
			recoverDNS: a.dnsBlocked.Load(), recoverSync: a.davBlocked.Load(),
		} {
			if blocked {
				a.scheduleRecovery(id)
			}
		}
	}
	switch {
	case issue != nil && (previous == nil || *previous != *issue):
		diagnostics.Warn(ctx, "service.migration", "skipped", diagnostics.Reason(cmp.Or(issue.Reason, "conflict")))
	case issue == nil && err != nil && (!retry || previous != nil):
		diagnostics.Warn(ctx, "service.migration", "retry", diagnostics.Reason("unavailable"))
	case err == nil && retry:
		diagnostics.Info(ctx, "service.migration", "recovered")
	}
	return err != nil && issue == nil
}

func (a *api) recoverTasks(ctx context.Context) bool {
	if a.runtime.Tasks == nil {
		return false
	}
	err := a.runtime.Tasks.Recover(ctx)
	blocked := errors.Is(err, openwrt.ErrCronConflict)
	a.tasksBlocked.Store(blocked)
	return err != nil && !blocked
}
