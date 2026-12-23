package main

import (
	"context"
	"time"

	dnsruntime "capybara/internal/dnsrules/runtime"
	"capybara/internal/dnsstats"
	"capybara/internal/openwrt"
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
