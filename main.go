package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
	"capybara/internal/store"
	"capybara/internal/traffic"
	"capybara/internal/update"
)

// 前端和后端以同一个可执行文件部署到 OpenWrt.
//
//go:embed web/dist
var assets embed.FS

// 发布构建与侧边栏共用版本标签, 兼容名单来自同一次发布.
var version, upgradeFrom string

const usage = "usage: capybara install | capybara uninstall | capybara [-db path] [-listen address] [config [options] | version | record-shutdown | sample-dns | sample-traffic | sample-status | archive-traffic | sync-rules | sync-proxy-outlets | sync-hosts | sync-dns-subscriptions | backup-tasks | update-dns | run-task trigger id revision]"

func main() {
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), usage)
		flag.PrintDefaults()
	}
	addr := flag.String("listen", "", "override saved HTTP address (default 0.0.0.0:8080)")
	dbPath := flag.String("db", store.DefaultPath, "SQLite database file in a private directory")
	flag.Parse()
	if err := run(*addr, *dbPath, flag.Args()); err != nil {
		if flag.NArg() == 1 && (flag.Arg(0) == archiveCommand || flag.Arg(0) == sampleCommand) {
			archiveFailure(err)
		} else if flag.NArg() > 0 && flag.Arg(0) != "record-shutdown" {
			fmt.Fprintln(os.Stderr, err)
		} else {
			reason := "database"
			var network *net.OpError
			if errors.As(err, &network) {
				reason = "listener"
			}
			if errors.Is(err, openwrt.ErrManagementAccess) {
				reason = "management"
			}
			if errors.Is(err, update.ErrStorage) {
				reason = "storage"
			}
			if errors.Is(err, rebootlock.ErrBusy) {
				reason = "busy"
			}
			if flag.NArg() > 0 {
				reason = "unavailable"
			}
			diagnostics.Error(context.Background(), "service.fatal", "failed", diagnostics.Reason(reason))
		}
		os.Exit(1)
	}
}

func run(addr, path string, args []string) error {
	// 独立执行器只读取已保存版本, 在面板停服和系统重启后仍由 cron 调用.
	if len(args) == 1 && openwrt.IsSyncCommand(args[0]) && addr == "" && path == store.DefaultPath {
		return syncCommand(args[0])
	}
	if len(args) == 4 && args[0] == "run-task" && addr == "" && path == store.DefaultPath {
		if os.Geteuid() != 0 {
			return os.ErrPermission
		}
		return openwrt.NewTaskManager(openwrt.New()).Dispatch(args[1], args[2], args[3], os.Stdout)
	}
	// 下载校验只读取构建标签, 保持本机数据库和服务状态.
	if len(args) == 1 && args[0] == "version" {
		fmt.Println(version)
		return nil
	}
	// 服务管理交给 procd, 数据库迁移和监听检查由正式进程负责.
	if len(args) > 0 && (args[0] == "install" || args[0] == "uninstall") {
		return serviceCommand(addr, path, args, os.Stdout)
	}
	shutdown := len(args) == 1 && args[0] == "record-shutdown"
	archive := len(args) == 1 && args[0] == archiveCommand
	dnsSample := len(args) == 1 && args[0] == "sample-dns" && addr == ""
	sample := len(args) == 1 && args[0] == sampleCommand
	statusSample := len(args) == 1 && args[0] == statusSampleCommand && addr == ""
	if len(args) > 0 && args[0] != "config" && !shutdown && !archive && !sample && !dnsSample && !statusSample {
		return errors.New(usage)
	}
	// 关机记录在系统已经进入关机流程后执行. 常规启动、配置命令和升级先保护数据库迁移.
	guard := &rebootlock.Transition{Path: rebootlock.Path}
	if !shutdown {
		if err := guard.Begin(); err != nil {
			return err
		}
		defer guard.End()
	}
	if len(args) > 0 {
		// 命令行也可能是切换文件后的首个进程. 在打开数据库前保证程序目录落盘.
		if err := update.SyncInstalled(); err != nil {
			return update.ErrStorage
		}
		if dnsSample {
			return runDNSSample(path)
		}
		if statusSample {
			return runStatusSample(path)
		}
		if sample {
			return runTrafficSample(path)
		}
		if archive {
			return runTrafficArchive(path)
		}
		db, err := store.Open(path)
		if err != nil {
			return err
		}
		defer db.Close()
		if shutdown {
			device := openwrt.New()
			powerErr := recordShutdown(db, device)
			ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			_ = traffic.CaptureWAN(ctx, device, db)
			_ = sampleProxyTraffic(ctx, device, db)
			_ = traffic.SampleWiFi(ctx, device, db)
			_ = traffic.SampleDeviceMeter(ctx, device, db)
			return powerErr
		}
		return configure(context.Background(), db, args[1:], os.Stdout)
	}
	lock, err := update.LockService()
	if err != nil {
		return err
	}
	if lock != nil {
		defer lock.Close()
	}
	database, err := store.DatabasePath(path)
	if err != nil {
		return err
	}
	trial, err := update.BeginTrial(database)
	if err != nil {
		diagnostics.Error(context.Background(), "service.recovery", "failed", diagnostics.Reason("storage"))
		return err
	}
	if trial != nil {
		// defer 逆序执行, 回退前关闭候选版本的监听和数据库.
		defer func() {
			if trial.Rollback() != nil {
				diagnostics.Error(context.Background(), "service.restart", "failed", diagnostics.Reason("rollback"))
			}
		}()
		// 旧更新器也能启动新程序. 在接触本机数据库和系统配置前, 用新程序内置的名单复核.
		if err := trial.CheckUpgrade(context.Background(), version, upgradeFrom); err != nil {
			reason := "verification"
			if errors.Is(err, update.ErrIncompatible) {
				reason = "update_incompatible"
			}
			diagnostics.Error(context.Background(), "service.restart", "failed", diagnostics.Reason(reason))
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return serve(ctx, addr, database, path, trial, guard)
}

// net/http 的底层报错可能包含对端输入. 仅写入固定故障码.
type httpErrorLog struct{}

func (httpErrorLog) Write(data []byte) (int, error) {
	diagnostics.Error(context.Background(), "http.request", "failed", diagnostics.Reason("response"))
	return len(data), nil
}
