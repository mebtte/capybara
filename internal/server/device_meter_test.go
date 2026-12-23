package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

type scopedDeviceRouter struct {
	*fakeRouter
	meter openwrt.DeviceMeter
}

func (r *scopedDeviceRouter) DeviceMeter(context.Context) (openwrt.DeviceMeter, error) {
	return r.meter, nil
}

func TestDeviceMeterAPI(t *testing.T) {
	db := openDatabase(t, filepath.Join(t.TempDir(), "db", "test.db"))
	r := &scopedDeviceRouter{fakeRouter: &fakeRouter{devices: []openwrt.Device{
		{MAC: trafficMAC, Connection: "wired"}, {MAC: peerMAC, Connection: "wifi", SSID: "home"},
	}}, meter: openwrt.DeviceMeter{Epoch: "a", Rows: map[string]openwrt.DeviceCounts{}}}
	if err := traffic.SampleDeviceMeter(t.Context(), r, db); err != nil {
		t.Fatal(err)
	}
	r.meter.Rows[trafficMAC] = openwrt.DeviceCounts{Internet: openwrt.Traffic{Upload: 100, Download: 40}, LAN: openwrt.Traffic{Download: 50}}
	r.meter.Rows[peerMAC] = openwrt.DeviceCounts{LAN: openwrt.Traffic{Upload: 50}}
	h := New(r, fstest.MapFS{"index.html": {Data: []byte("home")}}, db).(*api)
	defer h.traffic.Stop()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	list := func(want uint64) {
		t.Helper()
		resp := settingRequest(h, c, devicesPath, "GET", "", nil)
		var data struct{ Traffic7d, TrafficInternet7d, TrafficLAN7d map[string]uint64 }
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &data) != nil ||
			data.Traffic7d[trafficMAC] != want || data.TrafficInternet7d[trafficMAC]+data.TrafficLAN7d[trafficMAC] != want ||
			data.TrafficLAN7d[peerMAC] != 50 || data.Traffic7d[peerMAC] != 50 {
			t.Fatal(resp.Code, resp.Body.String())
		}
	}
	list(190)
	resp := settingRequest(h, c, trafficPath+trafficQuery, "GET", "", nil)
	var data traffic.DeviceReports
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &data) != nil || !data.Classified || data.Internet == nil ||
		data.LAN == nil || data.Internet.Totals[2].Upload != 100 || data.LAN.Totals[2].Download != 50 || data.Totals[2].Download != 90 {
		t.Fatal(resp.Code, resp.Body.String())
	}
	for _, scope := range []string{"trafficLAN", "trafficInternet", "unknown", "trafficLAN&scope=trafficInternet"} {
		want := http.StatusOK
		if scope != "trafficLAN" && scope != "trafficInternet" {
			want = http.StatusBadRequest
		}
		if got := settingRequest(h, c, sessionPath+"/device-rates?scope="+scope, "GET", "", nil); got.Code != want {
			t.Fatal(scope, got.Code)
		}
	}
	if got := resetRequest(h, c, resetBody, nil); got.Code != http.StatusNoContent {
		t.Fatal(got.Code)
	}
	list(0)
	if got := resetRequest(h, c, resetBody, nil); got.Code != http.StatusPreconditionFailed {
		t.Fatal("stale reset", got.Code)
	}
}
