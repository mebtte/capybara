package main

import (
	"context"
	"os"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/rebootlock"
	"capybara/internal/rulesync"
)

// cron 直接调用独立进程, 与面板共用数据目录、写锁和生效核验.
func syncWebDAV(hosts bool) error {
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
	if !hosts && p.Pending() {
		if err := p.Recover(ctx); err != nil {
			return err
		}
	}
	return rulesync.New("/", openwrt.New(), p).For(hosts).Auto(ctx)
}
