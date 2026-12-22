package openwrt

import (
	"encoding/json"
	"math"
	"net/netip"
)

type DiskUsage struct {
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}

type Interface struct {
	Up       bool     `json:"up"`
	Address  string   `json:"address"`
	Protocol string   `json:"protocol"`
	Device   string   `json:"device"`
	Uptime   uint64   `json:"uptime"`
	Rate     *WANRate `json:"rate,omitempty"`
	// WAN 网络设备当前的内核累计字节数, 计数周期由接口本身决定.
	Traffic *Traffic `json:"traffic,omitempty"`
}

// 独立解析可选字段, 某个值缺失或格式异常时仍展示其他有效指标.
func optional[T any](raw json.RawMessage) T {
	var value T
	if len(raw) != 0 && json.Unmarshal(raw, &value) != nil {
		var zero T
		return zero
	}
	return value
}

func readDiskUsage(raw json.RawMessage) *DiskUsage {
	// ubus 的 root 按 KiB 上报. 直接使用 used, 让文件系统的预留空间保持在空闲容量中.
	const kib = 1024
	root := optional[struct {
		Total uint64  `json:"total"`
		Used  *uint64 `json:"used"`
	}](raw)
	if root.Total == 0 || root.Total > math.MaxUint64/kib || root.Used == nil || *root.Used > root.Total {
		return nil
	}
	return &DiskUsage{Total: root.Total * kib, Used: *root.Used * kib}
}

func readInterface(raw json.RawMessage) Interface {
	fields := optional[map[string]json.RawMessage](raw)
	result := Interface{
		Up:       optional[bool](fields["up"]),
		Protocol: optional[string](fields["proto"]),
		Device:   optional[string](fields["l3_device"]),
		Uptime:   optional[uint64](fields["uptime"]),
	}
	if result.Device == "" {
		result.Device = optional[string](fields["device"])
	}
	addresses := optional[[]json.RawMessage](fields["ipv4-address"])
	if len(addresses) > 0 {
		var first struct {
			Address string `json:"address"`
		}
		if json.Unmarshal(addresses[0], &first) == nil {
			if ip, err := netip.ParseAddr(first.Address); err == nil && ip.Is4() {
				result.Address = ip.String()
			}
		}
	}
	return result
}
