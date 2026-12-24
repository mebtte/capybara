package main

import (
	"context"
	"os"
	"time"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsrules/platform"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/rebootlock"
	"capybara/internal/rulesync"
	"capybara/internal/webdav"
)

// cron 直接调用独立进程, 与面板共用数据目录、写锁和生效核验.
func syncCommand(command string) error {
	if os.Geteuid() != 0 {
		return os.ErrPermission
	}
	lock, err := rebootlock.Activity(rebootlock.Path)
	if err != nil {
		return err
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	p := proxy.New()
	if (command == "sync-rules" || command == "sync-proxy-outlets") && p.Pending() {
		if err := p.Recover(ctx); err != nil {
			return err
		}
	}
	device := openwrt.New()
	d := dnsconfig.New(dnsconfig.Root, device, p, platform.Apply)
	// 独立进程也要保护本机 DoH 和域名订阅正在使用的代理出口.
	p.BindDoH(device)
	p.BindDNSRules(d.UsesOutlet)
	m := rulesync.New("/", device, p)
	m.BindDNS(d)
	switch command {
	case "sync-proxy-outlets":
		return m.Job(webdav.ProxyOutlets).Auto(ctx)
	case "backup-tasks":
		m.BindTasks(openwrt.NewTaskManager(device))
		return m.Job(webdav.Tasks).Auto(ctx)
	case "sync-dns-subscriptions":
		if err := m.Job(webdav.Subscriptions).Auto(ctx); err != nil {
			return err
		}
	case "update-dns":
	default:
		return m.For(command == "sync-hosts").Auto(ctx)
	}
	refresh, stop := context.WithTimeout(context.Background(), 20*time.Minute)
	defer stop()
	return d.Auto(refresh, command == "sync-dns-subscriptions")
}
