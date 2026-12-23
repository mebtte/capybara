package server

import (
	"context"
	"errors"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/store"
)

// 每次只清空一个字段, 上一次写入若中断在 UCI 提交与 SQLite 确认之间,
// 只需确认该步骤已生效. 先前已经清空的字段再次出现时视为外部修改.
func cleanupStep(c store.DeviceCleanup) store.DeviceCleanup {
	switch {
	case c.ProxyRevision != "":
		c.ProxyRevision = ""
	case c.Hostname != "":
		c.Hostname = ""
	case c.IP != "":
		c.IP = ""
	default:
		c.Upload, c.Download = 0, 0
	}
	return c
}

func (a *api) runDeviceCleanup(ctx context.Context, job store.DeviceCleanup) error {
	for {
		next := cleanupStep(job)
		committed, err := a.checkDeviceCleanup(ctx, job, next)
		if err != nil || next == job {
			return err
		}
		// 系统服务重载时允许页面刷新和后台采样. 进度提交会再次核对历史版本.
		if err := a.clearDeviceField(ctx, job, committed); err != nil {
			return err
		}
		if job.ProxyRevision != "" {
			// 先结算本小时的代理用量, 让最终删除事务能为首日使用的设备保留显示名.
			a.sampleProxyUsage(ctx)
		}
		if err := cleanupResult(a.db.AdvanceDeviceCleanup(ctx, job, next)); err != nil {
			return err
		}
		job = next
	}
}

func (a *api) checkDeviceCleanup(ctx context.Context, job, next store.DeviceCleanup) (bool, error) {
	a.history.mu.Lock()
	defer a.history.mu.Unlock()
	views, _, err := a.deviceViews(ctx, true)
	if err != nil {
		return false, err
	}
	v, ok := views[job.MAC]
	if !ok {
		v.plan.MAC = job.MAC
	}
	if v.row.Online || v.row.Blocked || v.plan.LastSeen != job.LastSeen {
		// 重连或拉黑使清理失效. 只取消旧任务, 保留记录和当前配置.
		if err := cleanupResult(a.db.FinishDeviceCleanup(ctx, job, false)); err != nil {
			return false, err
		}
		return false, errCleanupCancelled
	}
	if v.row.ConfigError || (v.plan != job && v.plan != next) {
		return false, errDeviceChanged
	}
	if next == job {
		return true, cleanupResult(a.db.FinishDeviceCleanup(ctx, job, true))
	}
	return v.plan == next, nil
}

// 复用单项编辑的写锁, 原值校验, 运行状态确认和回滚. 只处理目标 MAC 的设备配置.
func (a *api) clearDeviceField(ctx context.Context, job store.DeviceCleanup, committed bool) error {
	switch {
	case job.ProxyRevision != "":
		if committed {
			return a.proxy.Recover(ctx)
		}
		// 调用方已独占设备编辑锁, 与普通设置共用版本核对和恢复操作.
		err := a.proxy.Execute(ctx, proxy.Command{Action: "device", MAC: job.MAC, Revision: job.ProxyRevision, Mode: "direct"}, nil, nil)
		a.proxyResult(err)
		return err
	case job.Hostname != "":
		if committed {
			return a.router.RecoverDeviceHostname(ctx)
		}
		state, err := a.router.DeviceHostname(ctx, job.MAC)
		if err != nil {
			return err
		}
		if state.Hostname != job.Hostname {
			return errDeviceChanged
		}
		_, err = a.router.SetDeviceHostname(ctx, job.MAC, state.Revision, "")
		a.deviceNameResult(err)
		return err
	case job.IP != "":
		if committed {
			return a.router.RecoverDeviceIP(ctx)
		}
		state, err := a.router.DeviceIP(ctx, job.MAC)
		if err != nil {
			return err
		}
		if state.IP != job.IP {
			return errDeviceChanged
		}
		_, err = a.router.SetDeviceIP(ctx, job.MAC, state.Revision, "")
		if errors.Is(err, openwrt.ErrDeviceIPRecovery) || a.deviceIPBlocked.Load() {
			a.scheduleRecovery(recoverDeviceIP)
		}
		return err
	default:
		if committed {
			return a.router.RefreshDeviceLimits(ctx)
		}
		expected := openwrt.DeviceLimit{MAC: job.MAC, Upload: job.Upload, Download: job.Download}
		err := a.router.SetDeviceLimit(ctx, expected, openwrt.DeviceLimit{MAC: job.MAC})
		if errors.Is(err, openwrt.ErrLimitPending) {
			a.recordLimitFailure(ctx, err)
			a.scheduleRecovery(recoverLimits)
		}
		return err
	}
}
