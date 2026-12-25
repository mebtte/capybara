package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

type proxyTrafficInventoryRouter struct {
	router
	now       time.Time
	inventory openwrt.DeviceInventory
	err       error
	reads     int
}

func (r *proxyTrafficInventoryRouter) LocalTime(context.Context) (time.Time, error) {
	return r.now, nil
}

func (r *proxyTrafficInventoryRouter) DeviceInventory(context.Context) (openwrt.DeviceInventory, error) {
	r.reads++
	return r.inventory, r.err
}

func TestProxyTrafficDeviceNames(t *testing.T) {
	h, r, cookie := newCleanupAPI(t)
	h.WaitForSetup()
	ctx := t.Context()
	now, err := r.LocalTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const (
		aliasMAC      = trafficMAC
		configuredMAC = peerMAC
		detectedMAC   = "02:ab:cd:ef:12:36"
		offlineMAC    = "02:ab:cd:ef:12:37"
		historyMAC    = "02:ab:cd:ef:12:38"
		forgottenMAC  = "02:ab:cd:ef:12:39"
		unknownMAC    = "02:ab:cd:ef:12:40"
		sub           = "s0000000000000001"
	)
	nameRouter := &proxyTrafficInventoryRouter{router: r, now: now, inventory: openwrt.DeviceInventory{
		Online: []openwrt.Device{
			{MAC: configuredMAC, Hostname: "detected-configured"},
			{MAC: detectedMAC, Hostname: "detected"},
		},
		Configured: []openwrt.Device{
			{MAC: aliasMAC, Hostname: "configured-alias"},
			{MAC: configuredMAC, Hostname: "configured-online"},
			{MAC: offlineMAC, Hostname: "configured-offline"},
			{MAC: forgottenMAC, Hostname: "configured-forgotten"},
		},
	}}
	h.router = nameRouter
	snap := proxy.TrafficSnapshot{Epoch: "e", Enabled: true, Subscriptions: map[string]string{sub: "家庭"}}
	for _, id := range []string{aliasMAC, configuredMAC, detectedMAC, offlineMAC, historyMAC, forgottenMAC, unknownMAC, "test"} {
		snap.Counts = append(snap.Counts, proxy.TrafficCount{Source: id, Subscription: sub, Upload: 1})
	}
	if err := traffic.CaptureProxy(ctx, h.db, now, snap); err != nil {
		t.Fatal(err)
	}
	h.proxy = &proxyFixture{usage: snap}
	seen := now.Unix()
	if err := h.db.RecordDeviceHistory(ctx, []store.DeviceHistory{
		{MAC: detectedMAC, Hostname: "old-detected", LastSeen: seen},
		{MAC: historyMAC, Hostname: "historical", LastSeen: seen},
		{MAC: forgottenMAC, Hostname: "forgotten", LastSeen: seen},
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := h.db.DeleteDeviceRecord(ctx, forgottenMAC, seen, ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := h.db.SetDeviceAlias(ctx, aliasMAC, "", "书房电脑"); err != nil {
		t.Fatal(err)
	}

	read := func(query string) map[string]string {
		t.Helper()
		w := settingRequest(h, cookie, usagePath+query, http.MethodGet, "", nil)
		var got traffic.ProxyUsage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.History.Totals[0].Upload != 8 || got.Reason != "" {
			t.Fatal(w.Code, w.Body)
		}
		labels := make(map[string]string, len(got.Devices))
		for _, row := range got.Devices {
			if row.Upload != 1 || row.Deleted != (row.ID == forgottenMAC) {
				t.Fatal(row)
			}
			labels[row.ID] = row.Name
		}
		return labels
	}
	want := map[string]string{
		aliasMAC: "书房电脑", configuredMAC: "configured-online", detectedMAC: "detected", offlineMAC: "configured-offline",
		historyMAC: "historical", forgottenMAC: "forgotten", unknownMAC: unknownMAC, "capybara": "卡皮巴拉",
	}
	if names := read(""); !maps.Equal(names, want) {
		t.Fatal(names)
	}
	if _, err := h.db.SetDeviceAlias(ctx, aliasMAC, "书房电脑", ""); err != nil {
		t.Fatal(err)
	}
	want[aliasMAC] = "configured-alias"
	if names := read("?days=30"); !maps.Equal(names, want) || nameRouter.reads != 1 {
		t.Fatal(names, nameRouter.reads)
	}

	nameRouter.now = now.Add(time.Second)
	nameRouter.err = errors.New("inventory unavailable")
	want[aliasMAC], want[configuredMAC], want[detectedMAC], want[offlineMAC] = aliasMAC, configuredMAC, "old-detected", offlineMAC
	if names := read(""); !maps.Equal(names, want) || nameRouter.reads != 2 {
		t.Fatal(names, nameRouter.reads)
	}
	if history, err := h.db.DeviceHistory(ctx); err != nil || len(history) != 2 || history[0].Hostname != "old-detected" {
		t.Fatal(history, err)
	}
}
