package openwrt

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestDeviceEventsFilter(t *testing.T) {
	const wired, wifi, neighbor, local = "02:00:00:00:00:a1", "02:00:00:00:00:a2", "02:00:00:00:00:b1", "02:00:00:00:00:fe"
	s := deviceSnapshot{
		LAN: []string{"br-lan.10"}, WAN: []string{"eth1"},
		Ports: map[string]devicePort{
			"br-lan":    {Up: true, Bridge: true, Members: []string{"lan3", "phy0-ap0", "eth1"}, MAC: local},
			"br-lan.10": {Up: true, Wired: true},
			"lan3":      {Up: true, Wired: true},
			"phy0-ap0":  {Up: true, Wireless: true},
			"eth1":      {Up: true, Wired: true},
		},
		Stations: []deviceStation{{MAC: wifi, Dev: "phy0-ap0"}},
		Neighbors: "192.168.1.2 dev br-lan.10 lladdr " + wired + " REACHABLE\n" +
			"192.168.1.3 dev br-lan.10 lladdr " + neighbor + " REACHABLE",
	}
	var scope deviceEventScope
	s.collectDevices(bridgeFixture(), &scope)
	for _, tc := range []struct {
		e    DeviceEvent
		want bool
	}{
		{DeviceEvent{Kind: DeviceEventsReady}, true},
		{DeviceEvent{Kind: DeviceRefresh}, true},
		{DeviceEvent{Kind: DeviceWiFiJoin, Interface: "phy1-ap0", MAC: wifi}, true},
		{DeviceEvent{Kind: DeviceWiFiLeave, Interface: "phy0-ap0", MAC: wifi}, true},
		{DeviceEvent{Kind: DeviceWiFiJoin, Interface: "eth1", MAC: wifi}, false},
		{DeviceEvent{Kind: DeviceWiFiJoin, Interface: "phy1-ap0", MAC: local}, false},
		{DeviceEvent{Kind: DeviceBridgeJoin, Interface: "lan3", MAC: wired}, false},
		{DeviceEvent{Kind: DeviceBridgeJoin, Interface: "lan3", MAC: neighbor}, true},
		{DeviceEvent{Kind: DeviceBridgeJoin, Interface: "phy0-ap0", MAC: neighbor}, false},
		{DeviceEvent{Kind: DeviceBridgeLeave, Interface: "lan3", MAC: wired}, true},
		{DeviceEvent{Kind: DeviceReachable, Interface: "br-lan.10", MAC: wired, Address: "192.168.1.2"}, false},
		{DeviceEvent{Kind: DeviceReachable, Interface: "br-lan.10", MAC: wired, Address: "fd00::1"}, true},
		{DeviceEvent{Kind: DeviceUnreachable, Interface: "br-lan.10", MAC: wired}, false},
		{DeviceEvent{Kind: DeviceUnreachable, Interface: "br-lan.10", MAC: wifi}, false},
		{DeviceEvent{Kind: DeviceUnreachable, Interface: "br-lan.10", MAC: neighbor}, true},
		{DeviceEvent{Kind: DeviceReachable, Interface: "tun0", MAC: neighbor}, false},
	} {
		if got := scope.accept(tc.e, false); got != tc.want {
			t.Errorf("%+v: got %v", tc.e, got)
		}
	}
	if !scope.accept(DeviceEvent{Kind: DeviceBridgeJoin, Interface: "lan3", MAC: wired}, true) {
		t.Fatal("reconnection during a snapshot must trigger a follow-up")
	}
	if scope.accept(DeviceEvent{Kind: DeviceReachable, Interface: "tun0", MAC: wired}, true) {
		t.Fatal("unrelated neighbor during snapshot")
	}
	s.WAN = append(s.WAN, "br-lan.30")
	s.collectDevices(bridgeFixture(), &scope)
	if scope.accept(DeviceEvent{Kind: DeviceBridgeJoin, Interface: "lan3", MAC: neighbor}, false) {
		t.Fatal("shared bridge")
	}
}

func TestDeviceEventsReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		var attempts, notifications []time.Duration
		watch := func(ctx context.Context, emit func(DeviceEvent)) error {
			attempts = append(attempts, time.Since(start))
			if len(attempts) != 2 {
				emit(DeviceEvent{Kind: DeviceEventsReady})
			}
			if len(attempts) == 3 {
				time.Sleep(2 * time.Minute)
			}
			return errors.New("listener unavailable")
		}
		go runDeviceListener(ctx, "devices.wifi_events", watch, func(e DeviceEvent) {
			notifications = append(notifications, time.Since(start))
		})
		time.Sleep(124 * time.Second)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !slices.Equal(attempts, []time.Duration{0, time.Second, 3 * time.Second, 124 * time.Second}) ||
			!slices.Equal(notifications, []time.Duration{0, 3 * time.Second, 124 * time.Second}) {
			t.Fatal(attempts, notifications)
		}
	})
}
