package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const otherMAC = "02:ab:cd:ef:12:35"

func (r *fakeRouter) WatchDeviceEvents(ctx context.Context, emit func(openwrt.DeviceEvent)) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-r.deviceEvents:
			emit(e)
		}
	}
}

func historyRows(t *testing.T, a *api) map[string]store.DeviceHistory {
	t.Helper()
	rows, err := a.db.DeviceHistory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	byMAC := map[string]store.DeviceHistory{}
	for _, row := range rows {
		byMAC[row.MAC] = row
	}
	return byMAC
}

func listDevices(t *testing.T, a *api, c *http.Cookie) []openwrt.Device {
	t.Helper()
	w := settingRequest(a, c, devicesPath, "GET", "", nil)
	var response struct {
		Devices    []openwrt.Device
		RouterTime string
		TimeZone   string
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Devices == nil {
		t.Fatalf("device list: %d %s", w.Code, w.Body)
	}
	for _, d := range response.Devices {
		if !d.Online && d.LastSeen > 0 && (response.RouterTime == "" || response.TimeZone != "Asia/Shanghai") {
			t.Fatal("router time missing")
		}
	}
	return response.Devices
}

func TestDeviceHistoryWithoutBrowser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		signal := -54
		laptop := openwrt.Device{MAC: deviceNameMAC, Hostname: "laptop", Connection: "wifi", Interface: "phy0-ap0",
			SSID: "home", Band: "5g", Addresses: []string{"192.168.1.7", "fd00::7"}, Signal: &signal}
		r := &fakeRouter{zone: "Asia/Shanghai", devices: []openwrt.Device{laptop}, deviceEvents: make(chan openwrt.DeviceEvent)}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		start := time.Now()
		stop := a.StartDeviceHistory(t.Context())
		synctest.Wait()
		time.Sleep(2*time.Minute - deviceEventDelay)
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceRefresh}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		if got := historyRows(t, a)[deviceNameMAC]; got.LastSeen != start.Unix() || r.reads != 2 {
			t.Fatal("continuous samples should be batched", got)
		}

		// 读取失败既不视为离线也不续期. 恢复后使用最后一次真实观测时间.
		a.history.mu.Lock()
		r.failure = errors.New("snapshot unavailable")
		a.history.mu.Unlock()
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceBridgeLeave}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		if r.reads != 3 || len(a.history.recent) != 1 {
			t.Fatal("failed snapshot must keep last observation")
		}
		a.history.mu.Lock()
		r.failure = nil
		r.devices = nil
		a.history.mu.Unlock()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		want := start.Add(2 * time.Minute).Unix()
		if got := historyRows(t, a)[deviceNameMAC]; got.LastSeen != want || !slices.Equal(got.Addresses, laptop.Addresses) || r.reads != 4 {
			t.Fatal(got)
		}
		r.deviceNames = map[string]string{deviceNameMAC: "manual"}
		r.deviceIPs = map[string]string{deviceNameMAC: "192.168.1.11"}
		c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		offline := listDevices(t, a, c)[0]
		if offline.Online || offline.LastSeen != want || offline.Hostname != "manual" ||
			offline.FixedIP != r.deviceIPs[deviceNameMAC] || offline.SSID != laptop.SSID || offline.Band != laptop.Band ||
			!slices.Equal(offline.LastAddresses, laptop.Addresses) || offline.Signal != nil || offline.ConnectedSeconds != nil ||
			offline.Addresses == nil || len(offline.Addresses) != 0 || !openwrt.ValidRevision(offline.ForgetRevision) {
			t.Fatal(offline)
		}
		delete(r.deviceNames, deviceNameMAC)
		if got := listDevices(t, a, c)[0]; got.Hostname != "laptop" || got.LastSeen != want {
			t.Fatal("manual edits changed history", got)
		}
		laptop.Connection, laptop.SSID, laptop.Interface, laptop.Band = "wired", "", "lan2", ""
		laptop.Addresses = []string{"192.168.1.11"}
		r.devices = []openwrt.Device{laptop}
		got := listDevices(t, a, c)
		if len(got) != 1 || !got[0].Online || got[0].LastAddresses != nil || got[0].ForgetRevision != "" {
			t.Fatal("reconnected device", got)
		}
		time.Sleep(2 * time.Minute)
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceRefresh}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		stop()
		stopped := time.Now().Unix()
		if got := historyRows(t, a)[deviceNameMAC]; got.LastSeen != stopped || got.Connection != "wired" || got.SSID != "" {
			t.Fatal("shutdown flush", got)
		}
		time.Sleep(time.Hour)
		if historyRows(t, a)[deviceNameMAC].LastSeen != stopped {
			t.Fatal("sampling continued after shutdown")
		}
	})
}

func TestDeviceHistoryBatchAndRetry(t *testing.T) {
	db := openDatabase(t, filepath.Join(t.TempDir(), "data", "history.db"))
	var h deviceHistory
	d := openwrt.Device{MAC: deviceNameMAC, Connection: "wired"}
	now := time.Now()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := h.observe(ctx, db, []openwrt.Device{d}, now); err == nil {
		t.Fatal("canceled write succeeded")
	}
	if err := h.observe(t.Context(), db, nil, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows, err := db.DeviceHistory(t.Context())
	if err != nil || len(rows) != 1 || rows[0].LastSeen != now.Unix() {
		t.Fatal("missed disconnected device after retry", rows, err)
	}
	for _, delta := range []time.Duration{time.Minute, 2 * time.Minute, deviceSaveInterval + time.Minute} {
		if err := h.observe(t.Context(), db, []openwrt.Device{d}, now.Add(delta)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err = db.DeviceHistory(t.Context())
	if err != nil || len(rows) != 1 || rows[0].LastSeen != now.Add(time.Minute+deviceSaveInterval).Unix() {
		t.Fatal("periodic save", rows, err)
	}
}

func TestDeviceHistoryKeepsLastKnownWiFi(t *testing.T) {
	db := openDatabase(t, filepath.Join(t.TempDir(), "data", "history.db"))
	var h deviceHistory
	station := openwrt.Device{MAC: deviceNameMAC, Connection: "wifi", SSID: "home", Band: "5g", Interface: "wlan0"}
	bridge := openwrt.Device{MAC: deviceNameMAC, Connection: "unknown", Interface: "br-lan"}
	now := time.Now()
	for i, sample := range [][]openwrt.Device{{station}, {bridge}, nil} {
		if err := h.observe(t.Context(), db, sample, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.DeviceHistory(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Connection != "wifi" || rows[0].SSID != "home" || rows[0].Band != "5g" || rows[0].Interface != "wlan0" {
		t.Fatal(rows, err)
	}
}
