package main

import (
	"context"
	"errors"
	"os"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

const sampleCommand = "sample-traffic"

// 与 Web 服务分开运行, 先核验受管计划和已有数据库, 避免挂载点缺失时误建空库.
func runTrafficSample(path string) error {
	if err := openwrt.CheckSampleTarget(path); err != nil {
		return err
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() == 0 {
		return traffic.ErrArchiveWrite
	}
	db, err := store.Open(path)
	if err != nil {
		return traffic.ErrArchiveWrite
	}
	defer db.Close()
	if current, err := os.Lstat(path); err != nil || !os.SameFile(before, current) {
		return traffic.ErrArchiveWrite
	}
	device := openwrt.New()
	return errors.Join(sampleTraffic(context.Background(), device, db), pruneDNSHistory(device, db))
}

func sampleProxyTraffic(ctx context.Context, device *openwrt.Client, db *store.Store) error {
	return traffic.SampleProxy(ctx, device, db, proxy.ReadTraffic)
}

// WAN, WiFi, 代理与设备独立采样. 首次启动建立起点, 后续由整点任务续算, 零点结算前一天.
func sampleTraffic(parent context.Context, device *openwrt.Client, db *store.Store) error {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	wan, wifi, usage := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	go func() { usage <- sampleProxyTraffic(ctx, device, db) }()
	go func() { wan <- traffic.CaptureWAN(ctx, device, db) }()
	go func() {
		_ = device.SyncWiFiMeter(ctx)
		wifi <- traffic.SampleWiFi(ctx, device, db)
	}()
	meter := make(chan error, 1)
	go func() {
		_ = device.SyncDeviceMeter(ctx)
		meter <- traffic.SampleDeviceMeter(ctx, device, db)
	}()
	err := traffic.CaptureDevices(ctx, device, db)
	if errors.Is(err, openwrt.ErrNLBWMissing) || errors.Is(err, traffic.ErrNotDaily) || errors.Is(err, openwrt.ErrNLBWStopped) {
		err = nil
	}
	return errors.Join(<-wan, <-wifi, <-usage, <-meter, err)
}
