// 设备代理和全局域名规则分别由 procd 管理并使用各自的私有目录.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	filter "capybara/internal/dnsrules/runtime"
	"capybara/internal/layout"
	"capybara/internal/proxy/dnsrelay"
	"capybara/internal/proxy/meter"
)

func main() {
	ctx := context.Background()
	if len(os.Args) == 2 {
		var err error
		switch os.Args[1] {
		case "rules":
			run, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
			defer stop()
			err = withServiceLock(run, dnsrelay.RunRules)
		case "rules-stop":
			cleanup, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			err = withServiceLock(cleanup, filter.Cleanup)
		default:
			os.Exit(1)
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 {
		// network.uc 持有网络变更锁, 只允许固定的计数器初始化及清理操作.
		action := map[string]func(context.Context, string) error{"meter-prepare": meter.Prepare, "meter-stop": meter.Shutdown}[os.Args[1]]
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if action == nil || action(ctx, os.Args[2]) != nil {
			os.Exit(1)
		}
		return
	}
	const root, dir = layout.Proxy, "/var/run/capybara-proxy"
	go meter.Watch(ctx, root, dir)
	if err := dnsrelay.RunAt(ctx, root, dir); err != nil {
		os.Exit(1)
	}
}
