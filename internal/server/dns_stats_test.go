package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/dnsstats"
	"capybara/internal/dnsstats/model"
	"capybara/internal/openwrt"
)

func readDNSStats(t *testing.T, h *api, c *http.Cookie, query string) dnsstats.Report {
	t.Helper()
	w := settingRequest(h, c, dnsStatsPath+query, "GET", "", nil)
	var report dnsstats.Report
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil {
		t.Fatalf("got %d: %s", w.Code, w.Body)
	}
	return report
}

func TestDNSStatsAccessAndRanges(t *testing.T) {
	router := &fakeRouter{}
	h := newHandler(t, router).(*api)
	defer h.WaitForSetup()
	now, err := router.LocalTime(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	const domain, deviceIP = "ads.example", "192.168.1.20"
	minute := func(at time.Time, hits uint64) model.Minute {
		return model.Minute{At: at.Truncate(time.Minute).Unix(), Rules: true, Queries: hits, Blocked: hits,
			Domains: map[string]uint64{domain: hits}, Devices: map[string]uint64{deviceIP: hits}}
	}
	if err := h.db.ArchiveDNS(t.Context(), today, []model.Minute{minute(today.AddDate(0, 0, -2), 11)}); err != nil {
		t.Fatal(err)
	}
	h.dnsStats = dnsstats.Collector{Dir: filepath.Join(t.TempDir(), "run"), Rules: func(context.Context) (model.Snapshot, error) {
		return model.Snapshot{StartedAt: now.UnixNano(), Minutes: []model.Minute{minute(now, 7)}}, nil
	}}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := settingRequest(h, nil, dnsStatsPath, "GET", "", nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := settingRequest(h, c, dnsStatsPath, "GET", "", func(header http.Header) { header.Set("Origin", "https://other.test") }); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := settingRequest(h, c, dnsStatsPath, "POST", `{"enhanced":false}`, archiveHeaders); w.Code != 405 || w.Header().Get("Allow") != "GET" {
		t.Fatal(w.Code, w.Header())
	}
	if w := settingRequest(h, c, dnsStatsPath, "GET", "{}", nil); w.Code != 400 {
		t.Fatal(w.Code)
	}
	for _, q := range []string{"?range=1h", "?range=24h", "?range=2d", "?range=1d&range=1d", "?other=1", "?range=%zz"} {
		if w := settingRequest(h, c, dnsStatsPath+q, "GET", "", nil); w.Code != 400 {
			t.Fatal(q, w.Code)
		}
	}
	check := func(query string, days int, hits uint64) {
		t.Helper()
		report := readDNSStats(t, h, c, query)
		if len(report.Points) != days || report.Step != 86400 || !report.Start.Equal(today) ||
			report.Points[days-1].At != today.Unix() || !report.Enhanced || !openwrt.ValidRevision(report.Revision) ||
			report.Since != report.Points[0].At {
			t.Fatalf("unexpected period: %+v", report)
		}
		if len(report.Domains) != 1 || report.Domains[0] != (model.Ranking{Name: domain, Count: hits}) ||
			len(report.Devices) != 1 || report.Devices[0].Ranking != (model.Ranking{Name: deviceIP, Count: hits}) {
			t.Fatal(query, report.Domains, report.Devices)
		}
	}
	check("", 7, 18)
	check("?range=1d", 1, 7)
	for _, days := range []int{3, 7, 30, 90} {
		check(fmt.Sprintf("?range=%dd", days), days, 18)
	}
}

type dnsStatsRouter struct {
	*fakeRouter
	devicesErr error
}

func (r *dnsStatsRouter) Devices(ctx context.Context) ([]openwrt.Device, error) {
	if r.devicesErr != nil {
		return nil, r.devicesErr
	}
	return r.fakeRouter.Devices(ctx)
}

func TestDNSStatsDeviceNames(t *testing.T) {
	router := &dnsStatsRouter{fakeRouter: &fakeRouter{devices: []openwrt.Device{
		{MAC: deviceNameMAC, Hostname: "laptop", Addresses: []string{"192.168.1.12", "fd00:0:0:0::12"}},
		{MAC: otherMAC, Hostname: "printer", Addresses: []string{"::ffff:192.168.1.13", "192.168.1.15"}},
		{MAC: "02:ab:cd:ef:12:36", Addresses: []string{"192.168.1.14", "192.168.1.15"}},
	}}}
	h := newHandler(t, router).(*api)
	defer h.WaitForSetup()
	now, err := router.LocalTime(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ranking := []model.Ranking{
		{Name: "192.168.1.12", Count: 12}, {Name: "fd00::12", Count: 11},
		{Name: "192.168.1.13", Count: 10}, {Name: "192.168.1.14", Count: 9},
		{Name: "192.168.1.15", Count: 8}, {Name: "192.168.1.16", Count: 7},
	}
	minute := model.Minute{At: now.Truncate(time.Minute).Unix(), Rules: true, Devices: map[string]uint64{}}
	for _, row := range ranking {
		minute.Devices[row.Name] = row.Count
		minute.Blocked += row.Count
	}
	minute.Queries = minute.Blocked
	original := maps.Clone(minute.Devices)
	h.dnsStats = dnsstats.Collector{Dir: filepath.Join(t.TempDir(), "run"), Rules: func(context.Context) (model.Snapshot, error) {
		return model.Snapshot{StartedAt: now.UnixNano(), Minutes: []model.Minute{minute}}, nil
	}}
	if _, err := h.db.SetDeviceAlias(t.Context(), deviceNameMAC, "", "书房电脑"); err != nil {
		t.Fatal(err)
	}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(names ...string) {
		t.Helper()
		report := readDNSStats(t, h, c, "")
		if len(report.Devices) != len(ranking) || len(report.Devices) != len(names) {
			t.Fatalf("device ranking: %+v", report.Devices)
		}
		for i, row := range report.Devices {
			if row.Ranking != ranking[i] || row.DeviceName != names[i] {
				t.Errorf("device row %d: %+v, want %+v with name %q", i, row, ranking[i], names[i])
			}
		}
	}
	check("书房电脑", "书房电脑", "printer", "", "", "")
	changeAlias(t, h, c, deviceNameMAC, "书房电脑", "", 200, "")
	check("laptop", "laptop", "printer", "", "", "")
	router.devicesErr = errors.New("device list unavailable")
	check("", "", "", "", "", "")

	// DNS 读取仅装饰当前快照, 设备查询失败或反复刷新都不会修改排行和设备历史.
	if rows, err := h.db.DeviceHistory(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if !maps.Equal(minute.Devices, original) {
		t.Fatal(minute.Devices)
	}
}
