package openwrt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"strings"
)

// WiFiTrafficSample 按热点保存统计身份, 按 radio 保存当前接口计数, 时间由结算方统一填写.
type WiFiTrafficSample struct {
	Key      string
	Bands    map[string]WANObservation
	Internet map[string]WANObservation
	LAN      map[string]WANObservation
}

type wifiTrafficIdentity struct {
	Group    string `json:"group"`
	Sections string `json:"sections"`
}

func (cfg *wifiSnapshot) initTraffic() {
	groups, sections := map[string]int{}, map[string]int{}
	for _, id := range cfg.Identities {
		groups[id.Group]++
		sections[id.Sections]++
	}
	cfg.Traffic = make(map[string]WiFiTrafficSample, len(cfg.Networks))
	for _, n := range cfg.Networks {
		// 唯一分组标记可以跨改名和频段切换. 同一标记拆成多组时按配置段区分,
		// 匿名段的配置也相同时再用各自的 UCI ID 隔离.
		id := cfg.Identities[n.ID]
		key := "id:" + n.ID
		if id.Group != "" && groups[id.Group] == 1 {
			key = "group:" + id.Group
		} else if id.Sections != "" && sections[id.Sections] == 1 {
			key = "sections:" + id.Sections
		}
		digest := sha256.Sum256([]byte(key))
		cfg.Traffic[n.ID] = WiFiTrafficSample{
			Key: hex.EncodeToString(digest[:]), Bands: make(map[string]WANObservation),
			Internet: make(map[string]WANObservation), LAN: make(map[string]WANObservation),
		}
	}
}

func (cfg *wifiSnapshot) sampleTraffic(ctx context.Context, c *Client, root fs.FS) {
	cfg.initTraffic()
	if len(cfg.Networks) == 0 {
		return
	}
	boot, err := readBootID(root)
	if err != nil {
		return
	}

	// 同名接口被多个频段引用时, 等待下一次 netifd 快照确认归属.
	type owner struct {
		id, radio string
		index     int
	}
	devices := map[string]owner{}
	for _, n := range cfg.Networks {
		for _, band := range n.Runtime {
			name := cfg.Runtime[n.ID][band.Radio].Ifname
			if name == "" {
				continue
			}
			if _, seen := devices[name]; seen || band.State != "running" {
				devices[name] = owner{}
				continue
			}
			index, _ := wanIndex(root, name)
			devices[name] = owner{n.ID, band.Radio, index}
		}
	}
	maps.DeleteFunc(devices, func(_ string, d owner) bool { return d.index == 0 })
	if len(devices) == 0 {
		return
	}

	// 所有热点共用一次接口总量和一次分类读数. 读取前后核对接口编号, 排除重载时的同名重建.
	raw, err := fs.ReadFile(root, "proc/net/dev")
	if err != nil {
		return
	}
	meter := c.readWiFiMeter(ctx)
	for line := range strings.SplitSeq(string(raw), "\n") {
		name, data, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		dest := devices[name]
		if !ok || dest.index == 0 {
			continue
		}
		bytes, valid := parseDeviceBytes(data)
		index, err := wanIndex(root, name)
		if !valid || err != nil || index != dest.index {
			continue
		}
		// 从终端看, AP 接收是上传, AP 发送是下载.
		sample := cfg.Traffic[dest.id]
		sample.Bands[dest.radio] = WANObservation{
			BootID: boot, Device: name, IfIndex: index, Up: true,
			Traffic: Traffic{Upload: bytes.rx, Download: bytes.tx},
		}
		meter.apply(sample, dest.radio)
	}
}
