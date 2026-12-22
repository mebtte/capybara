package server

import (
	"context"
	"errors"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

// 先升级能够精确识别的受管命令. 管理员自行编辑的计划保留原内容, 临时故障继续重试.
func (a *api) upgradeRebootGuard(ctx context.Context) bool {
	if a.runtime.UpgradeRebootGuard == nil {
		return false
	}
	err := a.runtime.UpgradeRebootGuard(ctx)
	if errors.Is(err, openwrt.ErrTaskPending) {
		a.scheduleRecovery(recoverTasks)
	}
	conflict := errors.Is(err, openwrt.ErrCronConflict)
	a.rebootBlocked.Store(conflict)
	retry := err != nil && !conflict
	previous := a.rebootPending.Swap(retry)
	switch {
	case conflict:
		diagnostics.Warn(ctx, "reboot.guard", "skipped", diagnostics.Reason("conflict"))
	case retry && !previous:
		diagnostics.Warn(ctx, "reboot.guard", "retry", diagnostics.Reason("config"))
	case previous && !retry:
		diagnostics.Info(ctx, "reboot.guard", "recovered")
	}
	return retry
}
