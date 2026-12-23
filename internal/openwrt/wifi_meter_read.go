package openwrt

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// OpenWrt 精简版 nft 支持文本输出. 命名计数可以跨挂钩重建保留,
// 因此同时核对入口和出口实际绑定的设备及各自使用的计数器.
var (
	wifiMeterEpoch   = regexp.MustCompile(`(?m)^[ \t]*chain cb_wifi_v1_([a-f0-9]{32}) \{\s*\}`)
	wifiMeterCounter = regexp.MustCompile(`(?m)^[ \t]*counter ((?:internet|lan)_(?:up|down)_[1-9][0-9]*) \{\s*packets [0-9]+ bytes ([0-9]+)\s*\}`)
	wifiMeterChain   = regexp.MustCompile(`(?ms)^[ \t]*chain ((up|down)_[1-9][0-9]*) \{\s*type filter hook (ingress|egress) device ([a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}) priority -315; policy accept;(.*?)^[ \t]*\}`)
)

type wifiMeterDirection struct {
	device        string
	internet, lan uint64
}

type wifiMeterSnapshot struct {
	epoch      string
	directions map[string]wifiMeterDirection
}

func (c *Client) readWiFiMeter(ctx context.Context) wifiMeterSnapshot {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	table, err := c.localCommand(ctx, "/usr/sbin/nft", "-n", "list", "table", "netdev", "capybara_wifi_traffic")
	if err != nil {
		return wifiMeterSnapshot{}
	}
	return parseWiFiMeter(table)
}

func parseWiFiMeter(table string) wifiMeterSnapshot {
	table = strings.TrimSpace(table)
	if !strings.HasPrefix(table, "table netdev capybara_wifi_traffic {") || !strings.HasSuffix(table, "\n}") ||
		strings.Count(table, "chain cb_wifi_v1_") != 1 {
		return wifiMeterSnapshot{}
	}
	epoch := wifiMeterEpoch.FindStringSubmatch(table)
	if epoch == nil {
		return wifiMeterSnapshot{}
	}
	counts := make(map[string]uint64)
	for _, match := range wifiMeterCounter.FindAllStringSubmatch(table, -1) {
		value, err := strconv.ParseUint(match[2], 10, 64)
		if _, duplicate := counts[match[1]]; duplicate {
			return wifiMeterSnapshot{}
		}
		if err == nil {
			counts[match[1]] = value
		}
	}
	m := wifiMeterSnapshot{epoch: epoch[1], directions: make(map[string]wifiMeterDirection)}
	for _, match := range wifiMeterChain.FindAllStringSubmatch(strings.ReplaceAll(table, `"`, ""), -1) {
		name, device, rules := match[1], match[4], match[5]
		if (match[2] == "up") != (match[3] == "ingress") {
			continue
		}
		inet, ok := counts["internet_"+name]
		lan, local := counts["lan_"+name]
		peer := "daddr"
		if match[2] == "down" {
			peer = "saddr"
		}
		if !ok || !local || !strings.Contains(rules, "ip "+peer+" != @lan4 counter name internet_"+name+" return") ||
			!strings.Contains(rules, "ip6 "+peer+" != @lan6 counter name internet_"+name+" return") ||
			!strings.HasSuffix(strings.TrimSpace(rules), "counter name lan_"+name) {
			continue
		}
		if _, duplicate := m.directions[name]; duplicate {
			return wifiMeterSnapshot{}
		}
		m.directions[name] = wifiMeterDirection{device, inet, lan}
	}
	return m
}

func (m wifiMeterSnapshot) apply(sample WiFiTrafficSample, radio string) {
	o := sample.Bands[radio]
	id := strconv.Itoa(o.IfIndex)
	up, down := m.directions["up_"+id], m.directions["down_"+id]
	if up.device != o.Device || down.device != o.Device {
		return
	}
	// nft 表可在同次开机期间重建. 分类读数同时跟踪启动标识和表的世代.
	o.BootID += ":" + m.epoch
	o.Traffic = Traffic{Upload: up.internet, Download: down.internet}
	sample.Internet[radio] = o
	o.Traffic = Traffic{Upload: up.lan, Download: down.lan}
	sample.LAN[radio] = o
}
