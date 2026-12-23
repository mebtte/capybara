package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

type wifiUsageRouter struct {
	*wifiRouter
	now time.Time
	err error
}

func (r *wifiUsageRouter) LocalTime(context.Context) (time.Time, error) { return r.now, r.err }

func TestWiFiTrafficResponse(t *testing.T) {
	r := &wifiUsageRouter{wifiRouter: &wifiRouter{fakeRouter: &fakeRouter{}}, now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "wifi.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	bands := map[string]openwrt.WANObservation{
		"radio0": {Up: true, Device: "secret-ifname", BootID: "secret-boot", IfIndex: 3, Traffic: openwrt.Traffic{Download: 100}},
	}
	const id = "default_radio0"
	r.config.Traffic = map[string]openwrt.WiFiTrafficSample{id: {Key: "secret-key", Bands: bands}}
	read := func(method, body string) map[string]traffic.Report {
		t.Helper()
		res := wifiRequest(h, c, method, body, nil)
		var data struct {
			Networks []openwrt.WiFiNetwork     `json:"networks"`
			Traffic  map[string]traffic.Report `json:"traffic"`
		}
		if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "secret-") ||
			json.Unmarshal(res.Body.Bytes(), &data) != nil || len(data.Networks) != 1 || data.Networks[0].ID != id {
			t.Fatal(res.Code, res.Body.String())
		}
		return data.Traffic
	}
	if data := read("POST", wifiAdd); len(data) != 1 || data[id].States[2] != "ready" || data[id].Totals[2].Download != 0 {
		t.Fatal(data)
	}
	r.now = r.now.Add(time.Minute)
	b := bands["radio0"]
	b.Traffic = openwrt.Traffic{Upload: 40, Download: 320}
	bands["radio0"] = b
	if data := read("GET", ""); len(data) != 1 || data[id].Totals[2] != (openwrt.Traffic{Upload: 40, Download: 220}) ||
		len(data[id].Daily) != 1 || data[id].Daily[0].Date != "2026-12-23" {
		t.Fatal(data)
	}
	// 路由器时间不可读时保留热点管理操作. 恢复后仍从最近一次保存的计数续算.
	r.err = errors.New("missing clock")
	if data := read("GET", ""); data != nil {
		t.Fatal(data)
	}
	r.err = nil
	r.now = r.now.Add(time.Minute)
	if data := read("PATCH", wifiDisable); data[id].States[2] != "ready" {
		t.Fatal(data)
	}
}

func TestWiFiTrafficScopesResponse(t *testing.T) {
	r := &wifiUsageRouter{wifiRouter: &wifiRouter{fakeRouter: &fakeRouter{}}, now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "wifi.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	bands := func(upload uint64) map[string]openwrt.WANObservation {
		return map[string]openwrt.WANObservation{"radio0": {
			Up: true, Device: "secret-if", BootID: "secret-generation", IfIndex: 4,
			Traffic: openwrt.Traffic{Upload: upload},
		}}
	}
	const id = "default_radio0"
	r.config.Traffic = map[string]openwrt.WiFiTrafficSample{
		id: {Key: "secret-key", Bands: bands(1), Internet: bands(2), LAN: bands(3)},
	}
	if res := wifiRequest(h, c, "POST", wifiAdd, nil); res.Code != http.StatusOK {
		t.Fatal(res.Code)
	}
	r.now = r.now.Add(time.Minute)
	r.config.Traffic[id] = openwrt.WiFiTrafficSample{Key: "secret-key", Bands: bands(99), Internet: bands(12), LAN: bands(8)}
	res := wifiRequest(h, c, "GET", "", nil)
	var data struct {
		Total  map[string]traffic.Report `json:"traffic"`
		Public map[string]traffic.Report `json:"trafficInternet"`
		Local  map[string]traffic.Report `json:"trafficLAN"`
	}
	if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "secret-") ||
		json.Unmarshal(res.Body.Bytes(), &data) != nil || data.Total[id].Totals[2].Upload != 15 ||
		data.Public[id].Totals[2].Upload != 10 || data.Local[id].Totals[2].Upload != 5 {
		t.Fatal(res.Code, res.Body.String())
	}
}
