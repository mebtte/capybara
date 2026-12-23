package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

func (a *api) devices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	rows, zone, err := a.deviceList(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	a.devicePolicyStatus(r.Context(), rows)
	// 时间读取独立于设备列表. 有离线历史时才查询 OpenWrt 当前时区.
	var routerTime string
	for _, row := range rows {
		if !row.Online && row.LastSeen != 0 {
			if local, err := a.router.LocalTime(r.Context()); err == nil {
				routerTime = local.Format(time.RFC3339)
			}
			break
		}
	}
	// 全部设备共用一次采样. 给可选的流量服务单独限时, 超时后仍返回设备信息.
	var totals, internet, lan map[string]uint64
	if len(rows) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		if window, err := traffic.MeterWindow(ctx, a.router, a.db, ""); err == nil {
			if window != nil {
				totals = window.SevenDays(rows, "")
				internet = window.SevenDays(rows, "trafficInternet")
				lan = window.SevenDays(rows, "trafficLAN")
			} else {
				totals = a.traffic.SevenDayTotals(ctx, a.router, rows)
			}
		}
		cancel()
	}
	writeJSON(w, struct {
		Devices           []openwrt.Device  `json:"devices"`
		RouterTime        string            `json:"routerTime,omitempty"`
		TimeZone          string            `json:"timeZone,omitempty"`
		Traffic7d         map[string]uint64 `json:"traffic7d,omitempty"`
		TrafficInternet7d map[string]uint64 `json:"trafficInternet7d,omitempty"`
		TrafficLAN7d      map[string]uint64 `json:"trafficLAN7d,omitempty"`
	}{rows, routerTime, zone, totals, internet, lan})
}

// 读取列表与清理共用同一份 MAC 视图. 自动识别的设备名仅用于展示.
type deviceView struct {
	row  openwrt.Device
	plan store.DeviceCleanup
}

// 别名也在忘记设备的确认范围内. 空别名沿用原版本, 恢复任务只记录需要逐项清理的系统配置.
func (v deviceView) forgetRevision() string {
	return openwrt.Revision(struct {
		store.DeviceCleanup
		Alias string `json:",omitempty"`
	}{v.plan, v.row.Alias})
}

func (a *api) deviceList(ctx context.Context) ([]openwrt.Device, string, error) {
	a.history.mu.Lock()
	views, zone, err := a.deviceViews(ctx, false)
	a.history.mu.Unlock()
	if err != nil {
		return nil, "", err
	}
	devices := make([]openwrt.Device, 0, len(views))
	for _, view := range views {
		d := view.row
		if d.Addresses == nil {
			d.Addresses = []string{}
		}
		if !d.Online && !d.Blocked && !d.ConfigError {
			d.ForgetRevision = view.forgetRevision()
		}
		devices = append(devices, d)
	}
	slices.SortFunc(devices, func(a, b openwrt.Device) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.LastSeen, a.LastSeen), cmp.Compare(a.MAC, b.MAC))
	})
	return devices, zone, nil
}

// 只在有对应策略的设备在线时核验一次系统状态. 查询超时仍返回配置, 由详情页提供诊断.
func (a *api) devicePolicyStatus(ctx context.Context, rows []openwrt.Device) {
	checkLimits, checkProxy := false, false
	for _, d := range rows {
		if d.Online {
			checkLimits = checkLimits || d.LimitConfigured
			checkProxy = checkProxy || d.ProxyConfigured
		}
	}
	if checkLimits {
		check, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		config, err := a.router.DeviceLimits(check)
		cancel()
		if err == nil {
			limits := make(map[string]openwrt.DeviceLimit, len(config.Limits))
			for _, limit := range config.Limits {
				limits[limit.MAC] = limit
			}
			for i := range rows {
				d := &rows[i]
				// 两次读取之间可能发生编辑. 只为完全匹配的配置展示生效状态.
				limit := limits[d.MAC]
				if d.Online && d.LimitConfigured && limit.Upload == d.LimitUpload && limit.Download == d.LimitDownload {
					d.LimitActive = &config.Active
				}
			}
		}
	}
	if checkProxy && a.proxy != nil {
		check, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		running, err := a.proxy.DeviceProxyRunning(check)
		cancel()
		if err == nil {
			for i := range rows {
				if rows[i].Online && rows[i].ProxyConfigured {
					rows[i].ProxyRunning = &running
				}
			}
		}
	}
}

// 调用方持有 history.mu. 写入故障期间仍展示现有数据, 清理须等所有观测值落盘.
func (a *api) deviceViews(ctx context.Context, cleanup bool) (map[string]deviceView, string, error) {
	now := time.Now()
	inventory, err := a.router.DeviceInventory(ctx)
	if err != nil {
		return nil, "", err
	}
	if err := a.history.observe(ctx, a.db, inventory.Online, now); cleanup && err != nil {
		return nil, "", err
	}
	if cleanup && inventory.ConfigError {
		return nil, "", errDeviceConfig
	}
	rows, err := a.db.DeviceHistory(ctx)
	if err != nil {
		return nil, "", err
	}
	views := make(map[string]deviceView, len(rows))
	for _, row := range rows {
		views[row.MAC] = deviceView{
			row: openwrt.Device{
				MAC: row.MAC, Hostname: row.Hostname, LastAddresses: row.Addresses,
				Connection: row.Connection, Interface: row.Interface, SSID: row.SSID,
				Band: row.Band, LastSeen: row.LastSeen, ConfigError: inventory.ConfigError,
			},
			plan: store.DeviceCleanup{MAC: row.MAC, LastSeen: row.LastSeen},
		}
	}
	for _, d := range inventory.Online {
		d.Online, d.LastSeen = true, now.Unix()
		if since := a.history.recent[d.MAC].since; d.ConnectedSeconds == nil && !since.IsZero() && !since.After(now) {
			seconds := uint64(now.Sub(since) / time.Second)
			d.ObservedSeconds = &seconds
		}
		views[d.MAC] = deviceView{row: d}
	}
	// 仅有配置的设备也可设置别名. 系统配置移除后保留别名, 仍可在离线列表中清空或忘记.
	aliases, err := a.db.DeviceAliases(ctx)
	if err != nil {
		return nil, "", err
	}
	for mac, alias := range aliases {
		v, exists := views[mac]
		if !exists {
			v.row = openwrt.Device{MAC: mac, Connection: "unknown", ConfigError: inventory.ConfigError}
			v.plan.MAC = mac
		}
		v.row.Alias = alias
		views[mac] = v
	}
	for _, cfg := range inventory.Configured {
		v, exists := views[cfg.MAC]
		if !exists {
			v.row = openwrt.Device{MAC: cfg.MAC, Connection: "unknown"}
		}
		if cfg.Hostname != "" {
			v.row.Hostname = cfg.Hostname
		}
		v.row.FixedIP = cfg.FixedIP
		v.row.LimitUpload, v.row.LimitDownload = cfg.LimitUpload, cfg.LimitDownload
		v.row.LimitConfigured = cfg.LimitUpload > 0 || cfg.LimitDownload > 0
		v.row.Blocked, v.row.ConfigError = cfg.Blocked, cfg.ConfigError || inventory.ConfigError
		v.plan = store.DeviceCleanup{MAC: cfg.MAC, LastSeen: v.row.LastSeen, Hostname: cfg.Hostname,
			IP: cfg.FixedIP, Upload: cfg.LimitUpload, Download: cfg.LimitDownload}
		views[cfg.MAC] = v
	}
	// 代理配置可以独立于 DHCP 保留. 读取失败仅暂停可能误删设置的清理.
	if a.proxy != nil {
		rows, err := a.proxy.Devices()
		if err != nil && cleanup {
			return nil, "", errDeviceConfig
		}
		for _, d := range rows {
			v, ok := views[d.MAC]
			if !ok {
				v.row = openwrt.Device{MAC: d.MAC, Connection: "unknown"}
				v.plan.MAC = d.MAC
			}
			v.row.ProxyConfigured = true
			v.row.ProxyMode = d.Mode
			v.plan.ProxyRevision = openwrt.Revision(d)
			views[d.MAC] = v
		}
	}
	return views, inventory.Zone, nil
}
