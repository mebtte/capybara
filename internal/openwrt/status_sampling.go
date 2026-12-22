package openwrt

import (
	"context"
	"sync"
	"time"
)

const (
	minSampleInterval = 250 * time.Millisecond
	maxSampleInterval = 15 * time.Second
)

func (c *Client) sampleStatus(ctx context.Context, system *System) {
	// 可选指标并行采集并共用时限, 让登录和状态刷新在个别服务异常时也能完成.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var samples sync.WaitGroup
	samples.Go(func() {
		system.WiFiCount, system.DeviceCount = c.statusCounts(ctx)
	})
	samples.Go(func() { system.WAN.Rate, system.WAN.Traffic = c.wan.sample(ctx, system.WAN) })
	cpu := c.cpu.usage(ctx)
	system.CPUUsage, system.CPUCores = cpu.percent, cpu.cores
	samples.Wait()
}

// 需要第二个读数时在锁外等待, 并发的状态请求可共享同一轮采样.
func sampleUsage[T any](ctx context.Context, sample func() (T, time.Duration)) T {
	var zero T
	for ctx.Err() == nil {
		reading, wait := sample()
		if wait == 0 {
			return reading
		}
		select {
		case <-ctx.Done():
			return zero
		case <-time.After(wait):
		}
	}
	return zero
}
