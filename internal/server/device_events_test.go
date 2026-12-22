package server

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

// 与采集协程在同一把锁下切换测试快照, 虚拟时钟只控制调度时点.
func setEventDevices(a *api, r *fakeRouter, devices ...openwrt.Device) {
	a.history.mu.Lock()
	defer a.history.mu.Unlock()
	r.devices = devices
}

func checkDeviceReads(t *testing.T, a *api, r *fakeRouter, want int) {
	t.Helper()
	a.history.mu.Lock()
	defer a.history.mu.Unlock()
	if r.reads != want {
		t.Fatalf("device reads = %d, want %d", r.reads, want)
	}
}

func TestDeviceEventsReconcileAndCoalesce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{deviceEvents: make(chan openwrt.DeviceEvent)}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		stop := a.StartDeviceHistory(t.Context())
		defer stop()
		synctest.Wait()
		time.Sleep(14 * time.Minute)
		synctest.Wait()
		checkDeviceReads(t, a, r, 1)

		setEventDevices(a, r, openwrt.Device{MAC: deviceNameMAC, Connection: "wired", Interface: "lan2"})
		for range 100 {
			r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceBridgeJoin, MAC: deviceNameMAC, Interface: "lan2"}
		}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		checkDeviceReads(t, a, r, 2)
		if seen := historyRows(t, a)[deviceNameMAC]; seen.Interface != "lan2" {
			t.Fatal("event burst", seen)
		}

		// 即使漏掉离开通知也按原来的时点补采, 每日清理和核对共用快照.
		setEventDevices(a, r)
		time.Sleep(time.Minute - deviceEventDelay)
		synctest.Wait()
		checkDeviceReads(t, a, r, 3)
		if len(a.history.recent) != 0 {
			t.Fatal("first reconciliation", a.history.recent)
		}
		setEventDevices(a, r, openwrt.Device{MAC: otherMAC, Connection: "wired", Interface: "lan1"})
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceEventsReady}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		checkDeviceReads(t, a, r, 4)
		if len(historyRows(t, a)) != 2 {
			t.Fatal("reconnected listener")
		}
		time.Sleep(15*time.Minute - deviceEventDelay)
		synctest.Wait()
		checkDeviceReads(t, a, r, 5)
	})
}

func TestDeviceEventsShortConnectionAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{deviceEvents: make(chan openwrt.DeviceEvent)}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		stop := a.StartDeviceHistory(t.Context())
		synctest.Wait()
		start := time.Now().Unix()
		join := openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiJoin, MAC: deviceNameMAC, Interface: "ap0", SSID: "home", Band: "2g"}
		r.deviceEvents <- join
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiLeave, MAC: deviceNameMAC, Interface: "ap0"}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		if got := historyRows(t, a)[deviceNameMAC]; got.LastSeen != start || got.SSID != "home" ||
			got.Band != "2g" || got.Connection != "wifi" || len(a.history.recent) != 0 {
			t.Fatal("lost short connection", got)
		}
		join.MAC = otherMAC
		r.deviceEvents <- join
		synctest.Wait()
		stop()
		if got := historyRows(t, a)[otherMAC]; got.LastSeen != time.Now().Unix() || got.Interface != "ap0" {
			t.Fatal("missing pending event at shutdown", got)
		}
	})
}

func TestDeviceEventsRoaming(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		laptop := openwrt.Device{MAC: deviceNameMAC, Connection: "wifi", Interface: "ap0", SSID: "home", Band: "2g",
			Hostname: "laptop", Addresses: []string{"192.168.1.9"}}
		r := &fakeRouter{devices: []openwrt.Device{laptop}, deviceEvents: make(chan openwrt.DeviceEvent)}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		stop := a.StartDeviceHistory(t.Context())
		defer stop()
		synctest.Wait()
		time.Sleep(4 * time.Minute)
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiJoin, MAC: deviceNameMAC, Interface: "ap1", Band: "5g", SSID: "home"}
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiLeave, MAC: deviceNameMAC, Interface: "ap0"}
		setEventDevices(a, r, openwrt.Device{MAC: deviceNameMAC, Connection: "wifi", Interface: "ap1", Band: "5g", SSID: "home"})
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		if len(a.history.recent) != 1 || a.history.recent[deviceNameMAC].Interface != "ap1" {
			t.Fatal("roaming", a.history.recent)
		}
		time.Sleep(3 * time.Minute)
		setEventDevices(a, r)
		left := time.Now().Unix()
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiLeave, MAC: deviceNameMAC, Interface: "ap1"}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		got := historyRows(t, a)[deviceNameMAC]
		if got.LastSeen != left || got.Interface != "ap1" || got.Band != "5g" || got.Hostname != "laptop" ||
			len(got.Addresses) != 1 || got.Addresses[0] != "192.168.1.9" {
			t.Fatal("last association", got)
		}
	})
}

func TestDeviceEventsForgetDuringCoalescing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{deviceEvents: make(chan openwrt.DeviceEvent), zone: "Asia/Shanghai"}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		stop := a.StartDeviceHistory(t.Context())
		defer stop()
		synctest.Wait()
		join := openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiJoin, MAC: deviceNameMAC, Interface: "ap0"}
		r.deviceEvents <- join
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		stale := listDevices(t, a, c)[0]
		// 另一端在合并窗口内确认忘记时, 必须先处理这一轮短暂重连.
		r.deviceEvents <- join
		synctest.Wait()
		forget(t, a, c, stale, 412)
		forget(t, a, c, listDevices(t, a, c)[0], 204)
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiLeave, MAC: deviceNameMAC, Interface: "ap0"}
		time.Sleep(deviceEventDelay)
		synctest.Wait()
		if got := historyRows(t, a); len(got) != 0 {
			t.Fatal("late event restored forgotten device", got)
		}
	})
}

func TestDeviceEventsDuringRead(t *testing.T) {
	a := newHandler(t, &fakeRouter{}).(*api)
	defer a.WaitForSetup()
	start := time.Now()
	newAP := openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiJoin, MAC: deviceNameMAC, Interface: "ap1", SSID: "guest", Band: "5g"}
	a.history.wifi.record(newAP, start.Add(time.Second))
	newAP.Kind = openwrt.DeviceWiFiLeave
	a.history.wifi.record(newAP, start.Add(2*time.Second))
	old := openwrt.Device{MAC: deviceNameMAC, Connection: "wifi", Interface: "ap0", SSID: "home", Band: "2g"}
	if err := a.history.observe(t.Context(), a.db, []openwrt.Device{old}, start); err != nil {
		t.Fatal(err)
	}
	if err := a.history.observe(t.Context(), a.db, nil, start.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if seen := historyRows(t, a)[deviceNameMAC]; seen.SSID != "guest" || seen.Band != "5g" ||
		seen.LastSeen != start.Add(2*time.Second).Unix() {
		t.Fatal("older snapshot replaced recent association", seen)
	}
}

func TestDeviceEventsDuringFailedCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{deviceEvents: make(chan openwrt.DeviceEvent)}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		stop := a.StartDeviceHistory(t.Context())
		defer stop()
		synctest.Wait()
		time.Sleep(15*time.Minute - deviceEventDelay/2)
		a.history.mu.Lock()
		r.failure = errors.New("inventory unavailable")
		a.history.mu.Unlock()
		at := time.Now().Unix()
		r.deviceEvents <- openwrt.DeviceEvent{Kind: openwrt.DeviceWiFiJoin, MAC: deviceNameMAC, Interface: "ap0"}
		time.Sleep(deviceEventDelay / 2)
		synctest.Wait()
		checkDeviceReads(t, a, r, 2)
		a.history.mu.Lock()
		r.failure = nil
		a.history.mu.Unlock()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		checkDeviceReads(t, a, r, 3)
		if got := historyRows(t, a)[deviceNameMAC]; got.LastSeen != at {
			t.Fatal("lost pending change", got)
		}
	})
}
