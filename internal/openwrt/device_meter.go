package openwrt

import (
	"context"
	_ "embed"
	"time"
)

//go:embed devicemeter/rules.uc
var deviceRules string

//go:embed devicemeter/apply.uc
var deviceApply string

const deviceLock = `let fs = require("fs"), path = "/var/run/capybara-device-traffic.lock";
let entry = fs.lstat(path);
if (entry && entry.type !== "file") exit(1);
let lock = fs.open(path, "a", 384);
if (!lock || !lock.lock("x")) exit(1);
`

var deviceMeterProgram = deviceLock + wifiMeterNetwork + deviceRules + limitDevicesCode + deviceApply

// 复用系统事件入口, 各自提交独立的 nft 事务. 设备计数故障时其它规则继续生效.
var deviceMeterShell = `(
    /usr/bin/ucode - <<'CAPYBARA_DEVICE_METER'
` + deviceMeterProgram + `
CAPYBARA_DEVICE_METER
) || logger -t capybara-device-traffic 'Failed to refresh device traffic counters'
`

func (c *Client) SyncDeviceMeter(ctx context.Context) error {
	return c.runUCIScript(ctx, deviceMeterProgram, nil, nil)
}

type DeviceCounts struct {
	Internet, LAN Traffic
}

type DeviceMeter struct {
	Epoch string
	Rows  map[string]DeviceCounts
}

func (c *Client) DeviceMeter(ctx context.Context) (DeviceMeter, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	table, err := c.localCommand(ctx, "/usr/sbin/nft", "-n", "list", "table", "netdev", "capybara_device_traffic")
	if err != nil {
		return DeviceMeter{}, err
	}
	return parseDeviceMeter(table)
}
