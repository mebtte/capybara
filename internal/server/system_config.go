package server

import (
	"context"
	"time"
)

// 启动时先恢复中断的配置变更, 再核对相关系统服务.
func (a *api) AdoptSystemConfig(ctx context.Context) {
	ctx = a.logs.Context(ctx)
	// 启动检查完成后再允许后台写入.
	a.activity.Lock()
	defer a.activity.Unlock()
	if a.cleanupUpdate(ctx, false) {
		a.scheduleRecovery(recoverUpdate)
	}
	// 旧版 cron 命令完成升级后才能用当前格式区分受管计划和外部改动.
	if a.upgradeRebootGuard(ctx) {
		a.scheduleRecovery(recoverReboot)
	}
	zone, stopZone := context.WithTimeout(ctx, 35*time.Second)
	if a.recoverTimezone(zone) {
		a.scheduleRecovery(recoverZone)
	}
	stopZone()
	if a.recoverTasks(ctx) {
		a.scheduleRecovery(recoverTasks)
	}
	if a.recoverDeviceName(ctx) {
		a.scheduleRecovery(recoverDeviceName)
	}
	if a.recoverDoH(ctx) {
		a.scheduleRecovery(recoverDoH)
	}
	if a.recoverProxy(ctx) {
		a.scheduleRecovery(recoverProxy)
	}
	if a.recoverDNS(ctx) {
		a.scheduleRecovery(recoverDNS)
	}
	if a.recoverSync(ctx, true) {
		a.scheduleRecovery(recoverSync)
	}
	if a.recoverDeviceIP(ctx) {
		a.scheduleRecovery(recoverDeviceIP)
	}
	// 限速和流量归档独立核对, 各自处理启动失败.
	check, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if a.refreshDeviceLimits(check) {
		a.scheduleRecovery(recoverLimits)
	}
	// 跨服务清理在确认单项配置后恢复, 逐步检查目标设备是否重连或被拉黑.
	if a.recoverDeviceCleanups(check) {
		a.scheduleRecovery(recoverDeviceCleanup)
	}
	a.scheduleTraffic(ctx)
	if a.recoverStatusHistory(ctx) {
		a.scheduleRecovery(recoverStatusHistory)
	}
	// 防火墙核验前已进行首轮 WiFi 恢复, 后台接手尚未完成的网段.
	a.checkWiFiRecovery()
}
