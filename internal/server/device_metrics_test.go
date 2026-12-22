package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/traffic"
)

type metricsRouter struct{ *fakeRouter }

func (r metricsRouter) DeviceLimits(context.Context) (openwrt.LimitConfig, error) {
	return openwrt.LimitConfig{Limits: []openwrt.DeviceLimit{{MAC: trafficMAC, Download: 2048}}, Active: true}, nil
}

func (f *proxyFixture) DeviceProxyRunning(context.Context) (bool, error) { return false, nil }

func (r metricsRouter) DeviceInventory(ctx context.Context) (openwrt.DeviceInventory, error) {
	inv, err := r.fakeRouter.DeviceInventory(ctx)
	inv.Configured = []openwrt.Device{{MAC: trafficMAC, LimitDownload: 2048}}
	return inv, err
}

func TestDeviceListMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		exact := uint64(340)
		wired := openwrt.Device{MAC: trafficMAC, Connection: "wired", Interface: "lan1"}
		wifi := openwrt.Device{MAC: otherMAC, Connection: "wifi", Interface: "phy0-ap0", SSID: "home", ConnectedSeconds: &exact}
		r := &fakeRouter{zone: "Asia/Shanghai", devices: []openwrt.Device{wired, wifi}}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		a.router = metricsRouter{r}
		a.proxy = &proxyFixture{devices: []proxy.Device{{MAC: trafficMAC, Mode: "smart"}}}
		c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		first := listDevices(t, a, c)
		if len(first) != 2 || !first[0].LimitConfigured || !first[0].ProxyConfigured || first[0].ProxyMode != "smart" ||
			first[0].LimitActive == nil || !*first[0].LimitActive || first[0].ProxyRunning == nil || *first[0].ProxyRunning ||
			first[1].LimitConfigured || first[1].ProxyConfigured || first[1].ObservedSeconds != nil || *first[1].ConnectedSeconds != exact {
			t.Fatalf("first sample: %+v", first)
		}
		time.Sleep(65 * time.Second)
		if d := listDevices(t, a, c)[0]; d.ObservedSeconds == nil || *d.ObservedSeconds != 65 || d.ConnectedSeconds != nil {
			t.Fatal("observed time", d)
		}
		r.devices = nil
		if d := listDevices(t, a, c)[0]; d.ObservedSeconds != nil || d.Online || !d.LimitConfigured || d.LimitActive != nil || d.ProxyRunning != nil {
			t.Fatal("offline", d)
		}
		time.Sleep(time.Second)
		r.devices = []openwrt.Device{wired}
		if d := listDevices(t, a, c)[0]; d.ObservedSeconds == nil || *d.ObservedSeconds != 0 {
			t.Fatal("reconnect", d)
		}
	})
}

func TestDeviceRatesEndpoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{zone: "Asia/Shanghai", devices: []openwrt.Device{{MAC: trafficMAC, Connection: "wired"}}}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		const path = sessionPath + "/device-rates"
		c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		if w := settingRequest(a, nil, path, "GET", "", nil); w.Code != 401 {
			t.Fatal("anonymous", w.Code)
		}
		if w := settingRequest(a, c, path, "PUT", "", nil); w.Code != 405 {
			t.Fatal("write", w.Code)
		}
		if w := settingRequest(a, c, path, "GET", "", func(h http.Header) { h.Set("Origin", "https://other.test") }); w.Code != 403 {
			t.Fatal("origin", w.Code)
		}
		check := func(n int) {
			t.Helper()
			w := settingRequest(a, c, path, "GET", "", nil)
			var values map[string]traffic.Rate
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &values) != nil || values == nil || len(values) != n {
				t.Fatal(w.Code, w.Body)
			}
			if v, ok := values[trafficMAC]; n == 1 && (!ok || v != (traffic.Rate{})) {
				t.Fatal(values)
			}
		}
		check(0)
		listDevices(t, a, c)
		reads := r.reads
		check(0)
		time.Sleep(2 * time.Second)
		check(1)
		if r.reads != reads {
			t.Fatal("polled device inventory")
		}
		r.devices = nil
		listDevices(t, a, c)
		check(0)
	})
}
