package openwrt

import (
	"context"
	"time"
)

const (
	wifiMeterNetPath  = "/etc/hotplug.d/net/96-capybara-wifi-traffic"
	wifiMeterKeepPath = "/lib/upgrade/keep.d/capybara-wifi-traffic"
	wifiMeterKeep     = wifiMeterNetPath + "\n" + wifiMeterKeepPath + "\n"
)

var WiFiMeterAssetPaths = []string{wifiMeterNetPath, wifiMeterKeepPath}

// 计数脚本独立运行. 即便内核缺少 netdev 双向挂钩, 仍能完成管理规则和热点限速的加载.
var wifiMeterShell = `(
    /usr/bin/ucode - <<'CAPYBARA_WIFI_METER'
` + wifiMeterProgram + `
CAPYBARA_WIFI_METER
) || logger -t capybara-wifi-traffic 'Failed to refresh WiFi traffic counters'
` + deviceMeterShell

// 共享网桥保持在线时可能只有网卡事件. 等待 netifd 公布 AP 后再核实所有接口,
// 后台任务关闭继承的标准流, 让 hotplug 继续处理其它网卡.
var wifiMeterNetHook = `#!/bin/sh
# capybara-wifi-traffic-v1
case "$ACTION" in
    add|move|remove)
        (
            sleep 2
` + wifiMeterShell + `
        ) </dev/null >/dev/null 2>&1 &
        ;;
esac
`

func validWiFiMeterAsset(name, content string) bool {
	return name == wifiMeterNetPath && content == wifiMeterNetHook ||
		name == wifiMeterKeepPath && (content == wifiMeterKeep || content == hookKeep(wifiMeterKeep))
}

// 先登记备份, 再发布独立的网卡入口. 每步均可按内容重入, 重试补齐中断留下的文件.
func ensureWiFiMeterHook(root string) error {
	for _, asset := range []struct{ name, data string }{
		{wifiMeterKeepPath, wifiMeterKeep}, {wifiMeterNetPath, wifiMeterNetHook},
	} {
		h, err := hookFor(root, asset.name)
		if err != nil {
			return err
		}
		if _, err := h.ensure(asset.data); err != nil {
			return err
		}
		current, err := h.read(inspectAsset)
		if err != nil || current != h.content(asset.data) {
			return errUnavailable
		}
	}
	return nil
}

// SyncWiFiMeter 在启动和整点采样前补齐网卡事件入口并核对计数器.
// 热点页面仅读取计数, 统计故障时继续保存无线接口总量.
func (c *Client) SyncWiFiMeter(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := ensureWiFiMeterHook(""); err != nil {
		return err
	}
	return c.runUCIScript(ctx, wifiMeterProgram, nil, nil)
}
