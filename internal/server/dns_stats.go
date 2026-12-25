package server

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsstats"
	"capybara/internal/openwrt"
	"capybara/internal/tasks"
)

const dnsStatsPath = sessionPath + "/dns-stats"

func (a *api) dnsStatsRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0)); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	period := "7d"
	if len(q) > 0 {
		period = q.Get("range")
	}
	days, ok := dnsstats.Period(period)
	if err != nil || !ok || len(q) > 1 || len(q["range"]) > 1 {
		w.WriteHeader(400)
		return
	}
	if a.dnsStats.Rules == nil || a.db == nil {
		dnsError(w, dnsconfig.ErrStorage)
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 7*time.Second)
	defer stop()
	// 优先使用含夏令时规则的路由器时区. 旧固件回退到流量统计使用的本地时钟.
	now, _, err := tasks.RouterTime(ctx)
	if err != nil {
		now, err = a.router.LocalTime(ctx)
		if err != nil {
			dnsError(w, dnsconfig.ErrStorage)
			return
		}
	}
	report := a.dnsStats.Report(ctx, a.db, now, days)
	// 旧版客户端仍可读取统一启用后的排行与所选时段.
	report.Enhanced = true
	report.Revision = openwrt.Revision("dns-statistics-on")
	report.Since = report.Points[0].At
	a.nameDNSDevices(ctx, report.Devices)
	writeJSON(w, report)
}

func (a *api) nameDNSDevices(ctx context.Context, rows []dnsstats.DeviceRanking) {
	if len(rows) == 0 {
		return
	}
	// 设备查询单独限时, 失败时仍返回已有的 DNS 统计.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	devices, err := a.router.Devices(ctx)
	if err != nil || len(devices) == 0 {
		return
	}
	aliases, _ := a.db.DeviceAliases(ctx)
	names := make(map[string]string, len(devices))
	owners := make(map[netip.Addr]string, len(devices))
	for _, device := range devices {
		names[device.MAC] = cmp.Or(aliases[device.MAC], device.Hostname)
		for _, raw := range device.Addresses {
			addr, err := netip.ParseAddr(raw)
			if err != nil {
				continue
			}
			addr = addr.Unmap()
			// 同一地址有多个当前归属时保留 IP.
			if mac, exists := owners[addr]; exists && mac != device.MAC {
				owners[addr] = ""
			} else {
				owners[addr] = device.MAC
			}
		}
	}
	for i := range rows {
		if addr, err := netip.ParseAddr(rows[i].Name); err == nil {
			rows[i].DeviceName = names[owners[addr.Unmap()]]
		}
	}
}
