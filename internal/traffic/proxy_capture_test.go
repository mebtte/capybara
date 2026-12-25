package traffic

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"capybara/internal/proxy"
	"capybara/internal/store"
)

const (
	proxyMAC  = "02:aa:bb:cc:dd:ee"
	proxySubA = "s0000000000000001"
	proxySubB = "s0000000000000002"
)

func proxySample() proxy.TrafficSnapshot {
	return proxy.TrafficSnapshot{
		Epoch: "e1", Enabled: true, Subscriptions: map[string]string{proxySubA: "甲"},
		Counts: []proxy.TrafficCount{{Source: proxyMAC, Subscription: proxySubA, Name: "甲", Upload: 100, Download: 200}},
	}
}

func saveProxySample(t *testing.T, db *store.Store, now time.Time, snap proxy.TrafficSnapshot) {
	t.Helper()
	if err := CaptureProxy(t.Context(), db, now, snap); err != nil {
		t.Fatal(err)
	}
}

func proxyView(t *testing.T, db *store.Store, now time.Time, snap proxy.TrafficSnapshot, q ProxyQuery) ProxyUsage {
	t.Helper()
	v, err := ProxyReport(t.Context(), db, now, snap, q, nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestProxyFirstSampleAndRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "proxy.db")
	db := openArchive(t, path)
	first := wanSample().At
	q := ProxyQuery{Days: 7}
	var snap proxy.TrafficSnapshot
	saveProxySample(t, db, first, snap)
	r := proxyView(t, db, first, snap, q)
	if r.Reason == "" || r.History.States[0] != loading || r.Devices == nil || r.Features == nil || r.Subscriptions == nil {
		t.Fatal(r)
	}
	waiting := proxy.TrafficSnapshot{Enabled: true, Subscriptions: map[string]string{proxySubA: "甲"}}
	r = proxyView(t, db, first, waiting, ProxyQuery{Days: 7, Subscription: proxySubA})
	if r.Reason == "" || r.History.States[0] != loading || findProxyRow(t, r.Subscriptions, proxySubA).Name != "甲" {
		t.Fatal(r)
	}
	snap = proxySample()
	if v := proxyView(t, db, first, snap, q); v.History.Totals[0].Download != 200 {
		t.Fatal(v)
	}
	saveProxySample(t, db, first, snap)
	snap.Counts[0].Download += 50
	at := first.Add(time.Minute)
	r = proxyView(t, db, at, snap, q)
	if r.History.Totals[0].Download != 250 || r.History.ResetAt == nil || !r.History.ResetAt.Equal(first) {
		t.Fatal(r)
	}
	h, err := db.ProxyTrafficHistory(ctx, "2026-12-31")
	if err != nil || h.Daily["2026-12-31"][store.ProxyTrafficKey{Source: proxyMAC, Subscription: proxySubA}].Download != 200 {
		t.Fatal(h, err)
	}
	// 代理停用后仍可补采已冻结的读数. 重启面板和重复执行使用同一计数基准.
	snap.Enabled = false
	saveProxySample(t, db, at, snap)
	db = openArchive(t, path)
	saveProxySample(t, db, at, snap)
	r = proxyView(t, db, at.Add(time.Minute), snap, q)
	if r.Reason == "" || r.History.Totals[0].Download != 250 {
		t.Fatal(r)
	}
	snap.Enabled, snap.Epoch = true, "e2"
	snap.Counts[0].Download = 300
	saveProxySample(t, db, at.Add(2*time.Minute), snap)
	saveProxySample(t, db, at, proxySample())
	r = proxyView(t, db, at.Add(3*time.Minute), snap, q)
	if r.History.Totals[0].Download != 550 || r.History.Totals[0].Upload != 200 {
		t.Fatal(r)
	}
}

func TestProxyMidnightAndRecovery(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "proxy.db"))
	snap := proxySample()
	first := wanSample().At
	saveProxySample(t, db, first, snap)
	boundary := midnight(first.AddDate(0, 0, 1)).Add(2 * time.Second)
	snap.Counts[0].Upload++
	saveProxySample(t, db, boundary, snap)
	snap.Counts[0].Upload += 4
	q := ProxyQuery{Days: 1}
	r := proxyView(t, db, boundary.Add(time.Hour), snap, q)
	if r.History.Start.Format(time.RFC3339) != "2027-01-01T00:00:00+08:00" || r.History.Daily[1].Upload != 101 ||
		r.History.Totals[0].Upload != 4 || r.History.Totals[1].Upload != 105 || r.Devices[0].Upload != 4 {
		t.Fatal(r)
	}
	q.Date = "2026-12-31"
	r = proxyView(t, db, boundary.Add(time.Hour), snap, q)
	if r.Devices[0].Upload != 101 || r.History.Totals[0].Upload != 4 {
		t.Fatal(r)
	}
	saveProxySample(t, db, boundary.Add(time.Hour), proxy.TrafficSnapshot{Enabled: true})
	r = proxyView(t, db, boundary.Add(time.Hour), proxy.TrafficSnapshot{Enabled: true}, q)
	if r.Reason == "" || r.History.Daily[1].Upload != 101 || r.History.States[0] != incomplete {
		t.Fatal(r)
	}
	saveProxySample(t, db, boundary.Add(time.Hour), snap)
	gap := boundary.Add(25 * time.Hour)
	snap.Counts[0].Upload += 10
	saveProxySample(t, db, gap, snap)
	r = proxyView(t, db, gap, snap, q)
	if r.History.Daily[1].State != incomplete || r.History.States[0] != incomplete || r.Devices[0].Upload != 101 {
		t.Fatal(r)
	}
	next := boundary.AddDate(0, 0, 2)
	saveProxySample(t, db, next, snap)
	snap.Counts[0].Upload += 9
	r = proxyView(t, db, next.Add(time.Hour), snap, q)
	if r.History.Totals[0].Upload != 9 || r.History.States[1] != incomplete {
		t.Fatal(r)
	}
}

func TestProxyUnexpectedReset(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "proxy.db"))
	snap := proxySample()
	first := wanSample().At
	saveProxySample(t, db, first, snap)
	stale := proxySample()
	stale.Counts[0].Upload--
	q := ProxyQuery{Days: 1}
	if result := proxyView(t, db, first, stale, q); result.History.Totals[0].Upload != 100 || result.Reason != "" {
		t.Fatal(result)
	}
	snap.Epoch = "e2"
	snap.Counts[0].Upload = 10
	at := first.Add(time.Minute)
	assertGap := func() {
		t.Helper()
		result := proxyView(t, db, at, snap, q)
		if result.History.States[0] != incomplete || result.Reason == "" || result.Devices[0].Upload != 110 ||
			result.History.Daily[0].Upload != 110 || result.History.Totals[0].Upload != 110 {
			t.Fatal(result)
		}
	}
	assertGap()
	saveProxySample(t, db, at, snap)
	assertGap()
	next := midnight(first.AddDate(0, 0, 1))
	saveProxySample(t, db, next, snap)
	snap.Counts[0].Upload++
	result := proxyView(t, db, next.Add(time.Hour), snap, q)
	if result.History.States[1] != incomplete || result.History.Totals[0].Upload != 1 || result.History.Totals[2].Upload != 111 || result.Reason != "" {
		t.Fatal(result)
	}
	q.Date = first.Format(time.DateOnly)
	if result := proxyView(t, db, next.Add(time.Hour), snap, q); result.Reason == "" || result.Devices[0].Upload != 110 {
		t.Fatal(result)
	}
}

func TestProxyConcurrentCapture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "proxy.db")
	db, other := openArchive(t, path), openArchive(t, path)
	first := wanSample().At
	saveProxySample(t, db, first, proxySample())
	var wg sync.WaitGroup
	for i := 1; i <= 12; i++ {
		wg.Go(func() {
			snap := proxySample()
			snap.Counts[0].Upload += uint64(i)
			if err := CaptureProxy(t.Context(), []*store.Store{db, other}[i%2], first.Add(time.Duration(i)*time.Minute), snap); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := SampleProxy(t.Context(), &historySource{now: first.Add(time.Hour)}, db, func(context.Context) (proxy.TrafficSnapshot, error) {
		return proxy.TrafficSnapshot{}, errors.New("transient")
	}); err == nil {
		t.Fatal("expected source error")
	}
	h, err := db.ProxyTrafficHistory(t.Context(), "2026-12-31")
	if err != nil || !h.Observed.Equal(first.Add(12*time.Minute)) || h.Daily["2026-12-31"][store.ProxyTrafficKey{Source: proxyMAC, Subscription: proxySubA}].Upload != 112 {
		t.Fatal(h, err)
	}
}
