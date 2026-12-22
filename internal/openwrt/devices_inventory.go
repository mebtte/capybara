package openwrt

import (
	"context"
	"slices"
	"strings"
)

// 设备列表在同一次采样中补齐限速和黑名单中的 MAC. 定时采样只需读取在线设备.
const deviceInventoryCode = deviceDetailsCode + deviceBlockHelpers + deviceLimitHelpers + `
snapshot.configError = !dhcpLoaded;
snapshot.limits = [];
snapshot.blocks = [];
function optionalConfig(name) {
    let path = "/etc/config/" + name;
    if (!fs.lstat(path)) return false;
    if (uci.load(path)) return true;
    snapshot.configError = true;
    return false;
}
if (optionalConfig("capybara"))
    uci.foreach("capybara", "device_limit", function(s) {
        let row = deviceLimit(s);
        if (row) push(snapshot.limits, row);
        else snapshot.configError = true;
    });
if (optionalConfig("wireless")) snapshot.blocks = deviceBlocks(uci);
// LuCI 的暂存配置可能包含新增的黑名单或静态租约, 等待提交后再清理.
let pending = require("uci").cursor();
for (let name in ["dhcp", "wireless", "capybara"])
    if (length(pending.changes(name))) snapshot.configError = true;
// 历史时间按路由器地区的夏令时规则显示. 时区独立于设备配置的可用性.
if (uci.load("/etc/config/system")) {
    let section = uci.get_first("system", "system");
    let zone = section && uci.get("system", section, "zonename");
    if (type(zone) === "string" && length(zone) <= 128 && match(zone, /^[A-Za-z][A-Za-z0-9_ +\/-]*$/))
        snapshot.zone = replace(zone, / /g, "_");
}
printf("%J", snapshot);
`

type deviceSettings struct {
	Hostname, IP string
	Unsupported  bool
}

func (s deviceSettings) automatic(name string) bool {
	return name != "" && name != "*" && !strings.EqualFold(s.Hostname, name)
}

func (s deviceSettings) apply(d *Device) {
	d.ConfigError = s.Unsupported || !(deviceNameRecord{Kind: "existing", Hostname: s.Hostname}).valid()
	if s.Hostname != "" {
		name := d.Hostname
		d.autoName = &name
		d.Hostname = s.Hostname
	}
	// 固定地址需等客户端续租后生效, 和当前可见地址分别展示.
	if ValidDeviceIP(s.IP) {
		d.FixedIP = s.IP
	} else {
		d.ConfigError = true
	}
}

// DeviceInventory 按 MAC 分别提供在线设备和正式配置. 同一设备可以同时属于两组.
type DeviceInventory struct {
	Online      []Device
	Configured  []Device
	ConfigError bool
	Zone        string
}

func (c *Client) DeviceInventory(ctx context.Context) (DeviceInventory, error) {
	snapshot, online, err := c.readOnlineDevices(ctx, deviceInventoryCode)
	if err != nil {
		return DeviceInventory{}, err
	}
	slices.SortFunc(snapshot.Limits, func(a, b DeviceLimit) int { return strings.Compare(a.MAC, b.MAC) })
	// 可疑配置仍保留管理入口. 全局错误暂停清理, DHCP 歧义只影响对应设备.
	result := DeviceInventory{
		Online: online,
		Zone:   snapshot.Zone,
		ConfigError: snapshot.ConfigError || snapshot.Settings == nil || snapshot.Limits == nil ||
			!validLimits(snapshot.Limits) || validateDeviceBlocks(snapshot.Blocks) != nil,
	}
	byMAC := make(map[string]Device, len(snapshot.Settings))
	for raw, settings := range snapshot.Settings {
		mac := DeviceMAC(raw)
		if mac == "" {
			continue
		}
		var d Device
		settings.apply(&d)
		byMAC[mac] = d
	}
	for _, row := range snapshot.Limits {
		if ValidDeviceLimit(row) && (row.Upload != 0 || row.Download != 0) {
			d := byMAC[row.MAC]
			d.LimitUpload, d.LimitDownload = row.Upload, row.Download
			byMAC[row.MAC] = d
		}
	}
	for _, row := range snapshot.Blocks {
		if mac := DeviceMAC(row.MAC); mac != "" {
			d := byMAC[mac]
			d.Blocked = true
			byMAC[mac] = d
		}
	}
	result.Configured = make([]Device, 0, len(byMAC))
	for mac, d := range byMAC {
		d.MAC, d.Connection, d.Addresses = mac, "unknown", []string{}
		result.Configured = append(result.Configured, d)
	}
	slices.SortFunc(result.Configured, func(a, b Device) int { return strings.Compare(a.MAC, b.MAC) })
	return result, nil
}
