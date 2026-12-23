package openwrt

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	deviceEpoch   = regexp.MustCompile(`(?m)^\s*chain cb_device_v1_([a-f0-9]{32}) \{\s*\}`)
	deviceSet     = regexp.MustCompile(`(?ms)^[ \t]*set ((internet|lan)_(up|down)) \{([^{}]*)(?:elements = \{([^{}]*)\}\s*)?\}`)
	deviceElement = regexp.MustCompile(`^([a-fA-F0-9:]{17}) (?:timeout [0-9a-z]+ )?(?:expires [0-9a-z]+ )?counter packets [0-9]+ bytes ([0-9]+)(?: expires [0-9a-z]+)?$`)
	deviceHook    = regexp.MustCompile(`(?ms)^[ \t]*chain (up|down)_[0-9]+ \{\s*type filter hook (ingress|egress) device "?([a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14})"? priority -316; policy accept;(.*?)^[ \t]*\}`)
)

// OpenWrt 精简版 nft 提供文本输出. 挂钩、四个集合及所有元素一起校验, 截断或缺项时等待重采.
func parseDeviceMeter(table string) (DeviceMeter, error) {
	table = strings.TrimSpace(table)
	epoch := deviceEpoch.FindStringSubmatch(table)
	if !strings.HasPrefix(table, "table netdev capybara_device_traffic {") || !strings.HasSuffix(table, "\n}") ||
		epoch == nil || strings.Count(table, "chain cb_device_v1_") != 1 {
		return DeviceMeter{}, errResponse
	}
	hooks := map[string]uint8{}
	for _, m := range deviceHook.FindAllStringSubmatch(table, -1) {
		bit := uint8(1)
		if m[1] == "down" {
			bit = 2
		}
		if (m[2] == "ingress") != (bit == 1) || hooks[m[3]]&bit != 0 ||
			!strings.Contains(m[4], "update @internet_"+m[1]+" ") || !strings.Contains(m[4], "update @lan_"+m[1]+" ") {
			return DeviceMeter{}, errResponse
		}
		hooks[m[3]] |= bit
	}
	if len(hooks) == 0 || strings.Count(table, "chain ") != 2*len(hooks)+1 {
		return DeviceMeter{}, errResponse
	}
	rows := make(map[string]DeviceCounts)
	sets := map[string]bool{}
	for _, m := range deviceSet.FindAllStringSubmatch(table, -1) {
		if sets[m[1]] || !strings.Contains(m[4], "type ether_addr") {
			return DeviceMeter{}, errResponse
		}
		sets[m[1]] = true
		if strings.TrimSpace(m[5]) == "" {
			continue
		}
		seen := map[string]bool{}
		for element := range strings.SplitSeq(m[5], ",") {
			item := deviceElement.FindStringSubmatch(strings.Join(strings.Fields(element), " "))
			if item == nil {
				return DeviceMeter{}, errResponse
			}
			mac := DeviceMAC(item[1])
			if mac == "" {
				continue
			}
			value, err := strconv.ParseUint(item[2], 10, 64)
			if err != nil || seen[mac] {
				return DeviceMeter{}, errResponse
			}
			seen[mac] = true
			counts := rows[mac]
			part := &counts.Internet
			if m[2] == "lan" {
				part = &counts.LAN
			}
			if m[3] == "up" {
				part.Upload = value
			} else {
				part.Download = value
			}
			rows[mac] = counts
		}
	}
	if len(sets) != 4 {
		return DeviceMeter{}, errResponse
	}
	return DeviceMeter{Epoch: epoch[1], Rows: rows}, nil
}
