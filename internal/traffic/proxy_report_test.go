package traffic

import (
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/store"
)

func findProxyRow(t *testing.T, rows []ProxyRow, id string) ProxyRow {
	t.Helper()
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("missing %s in %v", id, rows)
	return ProxyRow{}
}

func TestProxyReportAggregates(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "proxy.db"))
	ctx := t.Context()
	snap := proxySample()
	snap.Subscriptions[proxySubB] = "乙"
	snap.Counts = append(snap.Counts,
		proxy.TrafficCount{Source: proxyMAC, Subscription: proxySubB, Upload: 11, Download: 12},
		proxy.TrafficCount{Source: macA, Subscription: proxySubA, Upload: 23, Download: 31},
		proxy.TrafficCount{Source: "dns", Subscription: proxySubA, Upload: 7, Download: 8},
		proxy.TrafficCount{Source: "test", Subscription: proxySubA, Upload: 9, Download: 10},
		proxy.TrafficCount{Source: "rules", Subscription: proxySubB, Upload: 11, Download: 12},
		proxy.TrafficCount{Source: "update", Subscription: proxySubB, Upload: 13, Download: 14})
	now := wanSample().At
	saveProxySample(t, db, now, snap)
	if err := db.RecordDeviceHistory(ctx, []store.DeviceHistory{
		{MAC: macA, Hostname: "电脑", LastSeen: now.Unix()},
		{MAC: proxyMAC, Hostname: "电话", LastSeen: now.Unix()},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetDeviceAlias(ctx, proxyMAC, "", "手机"); err != nil {
		t.Fatal(err)
	}
	read := func(src, sub string) ProxyUsage {
		return proxyView(t, db, now, snap, ProxyQuery{Days: 7, Source: src, Subscription: sub})
	}
	all := read("", "")
	if len(all.Devices) != 3 || len(all.Subscriptions) != 2 || len(all.Features) != 0 ||
		all.History.Totals[2] != (openwrt.Traffic{Upload: 174, Download: 287}) ||
		findProxyRow(t, all.Devices, "capybara").Download != 44 || findProxyRow(t, all.Devices, macA).Name != "电脑" ||
		findProxyRow(t, all.Devices, proxyMAC).Name != "手机" {
		t.Fatal(all)
	}
	device := read(proxyMAC, proxySubA)
	if device.History.Totals[2] != (openwrt.Traffic{Upload: 100, Download: 200}) ||
		findProxyRow(t, device.Subscriptions, proxySubB).Download != 12 || findProxyRow(t, device.Devices, "capybara").Download != 18 ||
		findProxyRow(t, device.Devices, proxyMAC).Upload != 100 {
		t.Fatal(device)
	}
	system := read("capybara", proxySubB)
	if system.History.Totals[2] != (openwrt.Traffic{Upload: 24, Download: 26}) ||
		len(system.Features) != 4 || findProxyRow(t, system.Features, "test").Upload != 0 ||
		findProxyRow(t, system.Features, "rules").Download != 12 || findProxyRow(t, system.Features, "update").Download != 14 ||
		findProxyRow(t, system.Subscriptions, proxySubA).Upload != 16 {
		t.Fatal(system)
	}
}

func TestProxySubscriptionRetention(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "proxy.db"))
	snap := proxySample()
	first := wanSample().At
	saveProxySample(t, db, first, snap)
	snap.Subscriptions[proxySubA] = "新名称"
	saveProxySample(t, db, first.Add(time.Minute), snap)
	snap.Subscriptions = map[string]string{proxySubB: "新名称"}
	snap.Counts = append(snap.Counts, proxy.TrafficCount{Source: proxyMAC, Subscription: proxySubB, Upload: 1, Download: 4})
	saveProxySample(t, db, first.Add(2*time.Minute), snap)
	q := ProxyQuery{Days: 90, Subscription: proxySubA}
	r := proxyView(t, db, first.Add(3*time.Minute), snap, q)
	old, newSub := findProxyRow(t, r.Subscriptions, proxySubA), findProxyRow(t, r.Subscriptions, proxySubB)
	if !old.Deleted || old.Name != "新名称" || old.Upload != 100 || newSub.Deleted || newSub.Name != old.Name || newSub.Upload != 1 ||
		r.History.Totals[4].Upload != 100 {
		t.Fatal(r)
	}
	for i := 1; i <= 91; i++ {
		at := midnight(first.AddDate(0, 0, i))
		snap.Counts[1].Download++
		saveProxySample(t, db, at, snap)
		if i == 89 {
			q.Days = 1
			row := findProxyRow(t, proxyView(t, db, at, snap, q).Subscriptions, proxySubA)
			if !row.Deleted || row.Upload != 0 || row.Name != old.Name {
				t.Fatal(row)
			}
		}
	}
	h, err := db.ProxyTrafficHistory(t.Context(), "2000-01-01")
	if err != nil || len(h.Daily) != 90 || len(h.Subscriptions) != 1 || h.Subscriptions[proxySubB].Name != "新名称" {
		t.Fatal(h, err)
	}
	at := midnight(first.AddDate(0, 0, 91)).Add(time.Hour)
	r = proxyView(t, db, at, snap, ProxyQuery{Days: 90})
	if len(r.Subscriptions) != 1 || r.Subscriptions[0].ID != proxySubB || r.Subscriptions[0].Download != 89 ||
		len(r.History.Daily) != 90 || r.History.ResetAt != nil || r.History.States[4] != ready {
		t.Fatal(r)
	}
}

func TestProxyForgottenDevice(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "proxy.db"))
	snap, first := proxySample(), wanSample().At
	saveProxySample(t, db, first, snap)
	device := store.DeviceHistory{MAC: proxyMAC, Hostname: "电话", LastSeen: first.Unix()}
	if err := db.RecordDeviceHistory(ctx, []store.DeviceHistory{device}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetDeviceAlias(ctx, proxyMAC, "", "备用机"); err != nil {
		t.Fatal(err)
	}
	check := func(at time.Time, name string, deleted bool, upload uint64) {
		t.Helper()
		v := proxyView(t, db, at, snap, ProxyQuery{Days: 90, Source: proxyMAC})
		row := findProxyRow(t, v.Devices, proxyMAC)
		if row.Deleted != deleted || row.Name != name || row.Upload != upload {
			t.Fatal(row)
		}
	}
	if ok, err := db.DeleteDeviceRecord(ctx, proxyMAC, device.LastSeen, "旧别名"); err != nil || ok {
		t.Fatal(ok, err)
	}
	check(first, "备用机", false, 100)
	if ok, err := db.DeleteDeviceRecord(ctx, proxyMAC, device.LastSeen, "备用机"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	check(first, "备用机", true, 100)
	// 同 MAC 重连后, 以前的代理用量和新名称一起展示.
	device.Hostname, device.LastSeen = "新手机", device.LastSeen+60
	if err := db.RecordDeviceHistory(ctx, []store.DeviceHistory{device}); err != nil {
		t.Fatal(err)
	}
	check(first, "新手机", false, 100)
	job := store.DeviceCleanup{MAC: proxyMAC, LastSeen: device.LastSeen}
	if ok, err := db.BeginDeviceCleanup(ctx, job); err != nil || !ok {
		t.Fatal(ok, err)
	}
	check(first, "新手机", false, 100)
	if ok, err := db.FinishDeviceCleanup(ctx, job, true); err != nil || !ok {
		t.Fatal(ok, err)
	}
	check(first.AddDate(0, 0, 89), "新手机", true, 100)
	end := first.AddDate(0, 0, 90)
	saveProxySample(t, db, end, snap)
	check(end, proxyMAC, false, 0)
	if old, err := db.ProxyDeviceLabels(ctx, "2000-01-01"); err != nil || len(old) != 0 {
		t.Fatal(old, err)
	}
}
