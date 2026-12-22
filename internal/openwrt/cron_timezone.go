package openwrt

import (
	"context"
	"errors"
	"strings"
)

// 所有时区操作按 system -> cron 顺序持锁, 从快照到回滚期间保护各项受管计划.
func lockTimezone(ctx context.Context) (func(), error) {
	system, err := lockSystem(ctx)
	if err != nil {
		return nil, err
	}
	cron, err := lockCron(ctx)
	if err != nil {
		system()
		return nil, err
	}
	return func() { cron(); system() }, nil
}

func (m cronManager) reloadTimezone(ctx context.Context) error {
	unlock, err := lockTimezone(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.resumeTimezone(ctx); err != nil {
		return err
	}
	return m.applyTimezone(ctx, nil)
}

// 只在存在受管任务时刷新 crond. 守护进程是否运行和开机自启分别记录.
func (m cronManager) timezoneState(ctx context.Context) (cronState, error) {
	file, section, err := m.load()
	syncRules, _ := rulesCommand.present(file.body)
	syncHosts, _ := hostsCommand.present(file.body)
	if (err != nil || !section.plan.Enabled) && !strings.Contains(file.body, taskCommand) &&
		!archiveCommand.present(file.body) && !sampleCommand.present(file.body) && !syncRules && !syncHosts {
		return cronState{}, nil
	}
	state, err := m.state(ctx)
	if errors.Is(err, ErrCronMissing) {
		return cronState{}, nil
	}
	return state, err
}

// procd 返回成功后仍需核对实际运行状态和启动项, 包括手工启动但未设自启的服务.
func (m cronManager) startTimezoneCron(ctx context.Context, action string, enabled bool) error {
	if err := m.start(ctx, action); err != nil {
		return ErrCronStopped
	}
	state, err := m.state(ctx)
	if err != nil || !state.running || state.enabled != enabled {
		return ErrCronStopped
	}
	return nil
}

func (m cronManager) restoreTimezoneCron(ctx context.Context, record timezoneRecord, reload bool) error {
	if !record.Running {
		return nil
	}
	now, err := m.state(ctx)
	if err != nil {
		return err
	}
	if now.enabled != record.Enabled {
		action := "disable"
		if record.Enabled {
			action = "enable"
		}
		if err := m.command(ctx, action); err != nil {
			return err
		}
		if enabled, err := m.check(ctx, "enabled"); err != nil || enabled != record.Enabled {
			return ErrCronStopped
		}
	}
	// restart 可能已停止旧进程. 以操作前状态决定是否恢复, 以当前状态选择启动或重新加载时区.
	if !now.running {
		return m.startTimezoneCron(ctx, "start", record.Enabled)
	}
	if reload {
		return m.startTimezoneCron(ctx, "restart", record.Enabled)
	}
	return nil
}
