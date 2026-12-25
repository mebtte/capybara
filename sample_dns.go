package main

import (
	"context"
	"time"

	dnsruntime "capybara/internal/dnsrules/runtime"
	"capybara/internal/dnsstats"
	"capybara/internal/openwrt"
	"capybara/internal/store"
	"capybara/internal/tasks"
)

func runDNSSample(path string) error {
	if err := openwrt.CheckDNSSampleTarget(path); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	collector := dnsstats.Collector{Dir: dnsstats.RunDir, Rules: dnsruntime.Stats, DoH: openwrt.New().SampleDoH, Archive: dnsstats.Archive(path)}
	return collector.Collect(ctx, time.Now())
}

// 整点任务负责 DNS 服务停止期间的历史过期清理, 并沿用归档的本地日期口径.
func pruneDNSHistory(device *openwrt.Client, db *store.Store) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now, _, err := tasks.RouterTime(ctx)
	if err != nil {
		now, err = device.LocalTime(ctx)
		if err != nil {
			return err
		}
	}
	return db.PruneDNS(ctx, dnsstats.ArchiveCutoff(now))
}
