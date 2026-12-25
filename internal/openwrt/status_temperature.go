package openwrt

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"capybara/internal/store"
)

const maxTemperatureSensors = 24

func (c *Client) Temperatures(ctx context.Context) []store.Temperature {
	return readTemperatures(ctx, "/sys")
}

func readTemperatures(ctx context.Context, sys string) []store.Temperature {
	boards, _ := os.ReadFile(filepath.Join(sys, "firmware/devicetree/base/compatible"))
	flint := strings.Contains("\x00"+string(boards), "\x00glinet,gl-mt6000\x00")
	var result []store.Temperature
	thermalNames := make(map[string]bool)
	thermalCount := make(map[string]int)
	add := func(sensor store.Temperature) {
		if len(result) < maxTemperatureSensors {
			result = append(result, sensor)
		}
	}

	zones, _ := filepath.Glob(filepath.Join(sys, "class/thermal/thermal_zone[0-9]*"))
	for _, zone := range zones {
		if ctx.Err() != nil || len(result) == maxTemperatureSensors {
			break
		}
		name := sensorText(filepath.Join(zone, "type"))
		value, ok := temperatureValue(filepath.Join(zone, "temp"))
		if name == "" || !ok {
			continue
		}
		// thermal_zoneN 可能在重启后重排. 同类型有多个实例时用类型内的顺序区分.
		normalized := strings.ReplaceAll(name, "-", "_")
		thermalNames[normalized] = true
		thermalCount[normalized]++
		id := Revision([]any{"thermal", normalized, thermalCount[normalized]})
		add(store.Temperature{ID: id, Name: temperatureName(flint, name), Celsius: value})
	}

	inputs, _ := filepath.Glob(filepath.Join(sys, "class/hwmon/hwmon[0-9]*/temp[0-9]*_input"))
	for _, input := range inputs {
		if ctx.Err() != nil || len(result) == maxTemperatureSensors {
			break
		}
		dir := filepath.Dir(input)
		name := sensorText(filepath.Join(dir, "name"))
		// 内核可能把同一个 thermal zone 同时导出为同名的虚拟 hwmon.
		location, err := filepath.EvalSymlinks(dir)
		if name == "" || err != nil || thermalNames[strings.ReplaceAll(name, "-", "_")] &&
			(strings.Contains(location, "/virtual/thermal/") || strings.Contains(location, "/virtual/hwmon/")) {
			continue
		}
		value, ok := temperatureValue(input)
		if !ok {
			continue
		}
		channel := strings.TrimSuffix(filepath.Base(input), "_input")
		label := sensorText(filepath.Join(dir, channel+"_label"))
		hardware := filepath.Dir(location)
		if filepath.Base(hardware) == "hwmon" {
			hardware = filepath.Dir(hardware)
		}
		// 用真实设备路径和通道标识 hwmon, 避免把动态的 hwmonN 当成设备身份.
		id := Revision([]string{"hwmon", hardware, name, channel})
		title := temperatureName(flint, name)
		if label != "" {
			title = label
		} else if channel != "temp1" {
			title = fmt.Sprintf("%s · %s", title, channel)
		}
		add(store.Temperature{ID: id, Name: title, Celsius: value})
	}
	return result
}

func sensorText(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	value := strings.TrimSpace(string(raw))
	if len(value) > 96 || strings.ContainsFunc(value, unicode.IsControl) {
		return ""
	}
	return value
}

func temperatureValue(path string) (float64, bool) {
	raw, err := strconv.ParseInt(sensorText(path), 10, 32)
	// sysfs 温度单位为毫摄氏度. 过滤驱动异常值, 保留有效的零值和负温.
	return float64(raw) / 1000, err == nil && raw >= -100000 && raw <= 250000
}

func temperatureName(flint bool, name string) string {
	normalized := strings.ReplaceAll(name, "-", "_")
	if flint {
		switch normalized {
		case "cpu_thermal":
			return "SoC"
		case "mt7915_phy0":
			return "WiFi 2.4 GHz"
		case "mt7915_phy1":
			return "WiFi 5 GHz"
		case "mdio_bus:01":
			return "2.5G WAN"
		case "mdio_bus:07":
			return "2.5G LAN"
		}
	}
	if normalized == "cpu_thermal" {
		return "CPU"
	}
	return name
}
