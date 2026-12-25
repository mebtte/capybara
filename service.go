package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/firmware"
	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
	"capybara/internal/server"
	"capybara/internal/store"
	"capybara/internal/traffic"
	"capybara/internal/update"
)

type startup struct {
	addr, path string
	cronPath   string
	trial      *update.Trial
	recovery   *update.Recovery
	guard      *rebootlock.Transition
}

func serve(ctx context.Context, addr, path, cronPath string, trial *update.Trial, guard *rebootlock.Transition) error {
	web, err := fs.Sub(assets, "web/dist")
	if err != nil {
		return err
	}
	s := startup{addr: addr, path: path, cronPath: cronPath, trial: trial, guard: guard}
	var failure string
	if trial == nil {
		s.recovery, err = update.Recover(path)
		if err != nil {
			diagnostics.Error(ctx, "service.recovery", "failed", diagnostics.Reason("storage"))
			return update.ErrStorage
		}
		if update.WasRolledBack() {
			failure = "rollback"
			diagnostics.Error(ctx, "service.restart", "failed", diagnostics.Reason("restart"))
		} else if s.recovery != nil && s.recovery.Reverted {
			failure = "rollback"
		}
	}
	for {
		program := update.NewProgram(s.path)
		restart, err := s.run(ctx, web, program, failure)
		cleanupErr := program.Discard()
		if errors.Is(cleanupErr, update.ErrCleanupConflict) {
			diagnostics.Warn(ctx, "service.cleanup", "failed", diagnostics.Reason("conflict"))
		} else if cleanupErr != nil {
			diagnostics.Warn(ctx, "service.cleanup", "failed", diagnostics.Reason("storage"))
		}
		if !restart || ctx.Err() != nil {
			return err
		}
		// 本轮启动可能已经迁移数据目录, 重新打开和恢复都使用当前实际路径.
		current, pathErr := store.DatabasePath(s.cronPath)
		if pathErr != nil {
			return pathErr
		}
		s.path = current
		// exec 成功后内核直接接管. 快照写入或进程切换失败时重新打开当前版本.
		s.trial, s.recovery = nil, nil
		failure = "restart"
		switch {
		case errors.Is(cleanupErr, update.ErrCleanupConflict):
			failure = "conflict"
		case errors.Is(err, update.ErrVerification):
			failure = "verification"
		case errors.Is(err, update.ErrStorage):
			failure = "storage"
		}
		// 交接失败后继续运行旧版, 将未清理的文件纳入同一套恢复检查.
		if cleanupErr != nil {
			s.recovery, err = update.Recover(s.path)
			if err != nil {
				diagnostics.Warn(ctx, "service.recovery", "failed", diagnostics.Reason("storage"))
			}
		}
		diagnostics.Error(ctx, "service.restart", "failed", diagnostics.Reason(failure))
	}
}

func (s startup) run(ctx context.Context, web fs.FS, program *update.Program, failure string) (bool, error) {
	migration, err := store.Prepare(s.path)
	if err != nil {
		return false, err
	}
	defer migration.Close()
	addr := s.addr
	if addr == "" {
		port, err := migration.Port()
		if err != nil {
			return false, err
		}
		addr = address(port)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return false, err
	}
	defer listener.Close()
	device := openwrt.NewForListener(listener.Addr().String())
	// 优先处理上次中断的网段, 再核验管理防火墙和当前端口.
	device.RecoverWiFi(ctx)
	if s.trial != nil {
		// 切换前预检新版规则, 保留原版回退和断电重启所需的管理脚本.
		if err := device.CheckManagementUpgrade(ctx); err != nil {
			return false, err
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// 升级期间唯一允许的提交顺序为程序、目录同步、数据库. 任何中断都由
	// 固定路径上的程序配合 SQLite 的事务恢复处理, 保留本机最新的已提交数据.
	if err := s.trial.Activate(); err != nil {
		return false, update.ErrStorage
	}
	if err := device.EnsureManagementAccess(ctx); err != nil {
		return false, err
	}
	db, err := migration.Commit()
	if err != nil {
		return false, err
	}
	defer db.Close()
	s.logUpdate(ctx)

	svc := newService(device.SetManagementPort)
	tasks := openwrt.NewTaskManager(device)
	rt := server.Runtime{Tasks: tasks, Version: version, Updater: program, UpdateFailure: failure, Port: svc.port}
	// 默认数据库入口由安装器管理, 升级后由 procd 启动并从同一路径读取备份.
	if s.cronPath == store.DefaultPath {
		fw := firmware.New(db.Snapshot)
		fw.SaveTraffic = device.SaveTrafficForUpgrade
		rt.Firmware = fw
	}
	rt.RetryWiFi = func(ctx context.Context) bool { return device.RetryWiFi(ctx) == openwrt.WiFiRetry }
	rt.WiFiRecoveryStatus = device.WiFiRecoveryStatus
	rt.UpgradeRebootGuard = tasks.MigrateReboot
	rt.FinishUpdate = func() error { return s.recovery.Finish(s.trial) }
	if s.addr == "" && s.cronPath == store.DefaultPath && failure != "rollback" && program.Supported() {
		rt.MigrateInstallation = func(ctx context.Context) error {
			// 后台重试可能遇到已下载的下一版. 待它完成切换或清理, 再迁移登记的路径.
			if program.HasStaged() {
				return rebootlock.ErrBusy
			}
			err := openwrt.MigrateInstallation(ctx, initScript)
			// 即使只完成了部分原子交换, 后续更新也必须跟随真实路径.
			path, resolveErr := store.DatabasePath(s.cronPath)
			if resolveErr != nil {
				return errors.Join(err, resolveErr)
			}
			return errors.Join(err, program.RefreshInstallation(path))
		}
	}
	device.BeforeWiFiCommit = func(ctx context.Context) {
		// 采样限时并独立处理, 无线配置继续沿用原有的冲突校验和恢复流程.
		probe, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		_ = traffic.SampleWiFi(probe, device, db)
	}
	rt.SampleTraffic = func(ctx context.Context) {
		if err := sampleTraffic(ctx, device, db); err != nil && ctx.Err() == nil {
			archiveFailure(err)
		}
	}
	rt.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
		// 已登记的归档命令继续使用稳定的数据库入口.
		return device.TrafficSchedule(ctx, s.cronPath, apply, expected)
	}
	rt.Temperatures = device.Temperatures
	rt.ScheduleStatusHistory = func(ctx context.Context) error {
		return device.EnsureStatusHistorySchedule(ctx, s.cronPath)
	}
	if s.addr == "" {
		rt.ChangePort = svc.changePort
	}
	handler := server.NewWithRuntime(device, web, db, rt)
	svc.http.Handler = svc.guard(handler)
	// 交接旧配置所需的写操作在迁移提交之后执行.
	handler.AdoptSystemConfig(ctx)
	s.guard.End()
	stopSessionCleanup := startSessionCleanup(ctx, db.MaintainSessions)
	stopDeviceHistory := handler.StartDeviceHistory(ctx)
	svc.start(listener)
	tag := version
	if tag == "" {
		tag = "开发版"
	}
	diagnostics.Info(ctx, "service.start", "success", slog.String("version", tag))
	var requested bool
	select {
	case <-ctx.Done():
	case err = <-svc.failed:
	case <-program.Restarting():
		// 在后台更新任务交还文件锁前接手, 一直保护到新程序完成启动.
		err = s.guard.Begin()
		requested = err == nil
	}
	stopSessionCleanup()
	// Shutdown 等待触发更新的请求发送完响应, 再移交进程.
	grace, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	shutdownErr := svc.http.Shutdown(grace)
	stopDeviceHistory()
	handler.WaitForSetup()
	if shutdownErr != nil {
		diagnostics.Error(ctx, "service.stop", "failed", diagnostics.Reason("timeout"))
		return false, shutdownErr
	}
	diagnostics.Info(ctx, "service.stop", "success")
	if !requested || ctx.Err() != nil {
		return false, err
	}
	return true, s.guard.Handoff(func() error { return program.Exec(ctx, db.Snapshot) })
}

func (s startup) logUpdate(ctx context.Context) {
	if s.trial != nil {
		diagnostics.Info(ctx, "service.restart", "success", slog.String("version", version))
	}
	if s.recovery != nil {
		if s.recovery.Reverted {
			diagnostics.Warn(ctx, "service.recover_old", "success")
		}
		if s.recovery.Resumed {
			diagnostics.Info(ctx, "service.recover_new", "success")
		}
	}
}
