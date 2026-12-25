package openwrt

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"capybara/internal/store"
)

const statusHistoryCode = `
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let info = bus.call("system", "info", {});
let wan = bus.call("network.interface.wan", "status", {});
printf("%J", { memory: info?.memory, wan: wan });
`

// StatusSample 只读取必要的计数, 不执行会话页面的设备数量和实时速率采样.
func (c *Client) StatusSample(ctx context.Context, now time.Time) (store.StatusCounters, store.StatusPoint) {
	root := os.DirFS("/")
	boot, _ := readBootID(root)
	counter := store.StatusCounters{Time: now.Unix(), Boot: boot}
	if cpu, ok := c.cpu.read(); ok {
		counter.CPU = &store.StatusTick{Busy: cpu.busy, Idle: cpu.idle}
	}
	var point store.StatusPoint
	var result struct {
		Memory struct {
			Total     uint64  `json:"total"`
			Free      *uint64 `json:"free"`
			Available *uint64 `json:"available"`
		} `json:"memory"`
		WAN json.RawMessage `json:"wan"`
	}
	if c.runUCIScript(ctx, statusHistoryCode, nil, &result) == nil {
		memory := result.Memory
		available := memory.Available
		if available == nil || *available > memory.Total {
			available = memory.Free
		}
		if available != nil && memory.Total > 0 && *available <= memory.Total {
			used := 100 * float64(memory.Total-*available) / float64(memory.Total)
			point.Memory = &used
		}
		wan := readInterface(result.WAN)
		if wan.Up {
			// 计数读取期间的设备重建也会断开 WAN 曲线.
			index, err := wanIndex(root, wan.Device)
			if value, ok := c.wan.read(wan.Device); err == nil && ok {
				if current, err := wanIndex(root, wan.Device); err == nil && index == current {
					counter.WAN = &store.StatusLink{Device: wan.Device, Index: index, Uptime: wan.Uptime,
						Download: value.rx, Upload: value.tx}
				}
			}
		}
	}
	if counter.Time/60%5 == 0 {
		for _, sensor := range c.Temperatures(ctx) {
			if point.Temperatures == nil {
				point.Temperatures = make(map[string]float64)
			}
			point.Temperatures[sensor.ID] = sensor.Celsius
		}
	}
	return counter, point
}
