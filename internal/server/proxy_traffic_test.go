package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/traffic"
)

const usagePath = sessionPath + "/proxy-traffic"

func TestProxyTrafficAuthorization(t *testing.T) {
	h, _, cookie := newCleanupAPI(t)
	h.proxy = &proxyFixture{}
	foreign := func(h http.Header) { h.Set("Origin", "https://other.invalid") }
	for _, tc := range []struct {
		method, query string
		c             *http.Cookie
		headers       func(http.Header)
		want          int
	}{
		{"GET", "", nil, nil, 401},
		{"GET", "", cookie, foreign, 403},
		{"POST", "", cookie, nil, 405},
		{"GET", "?source=bad", cookie, nil, 400},
		{"GET", "?source=AA:BB:CC:DD:EE:FF", cookie, nil, 400},
		{"GET", "?source=capybara&source=capybara", cookie, nil, 400},
		{"GET", "?subscription=g0000000000000001", cookie, nil, 400},
		{"GET", "?subscription=s1", cookie, nil, 400},
		{"GET", "?days=2", cookie, nil, 400},
		{"GET", "?days=7&key=0", cookie, nil, 400},
		{"GET", "?date=2026-02-29", cookie, nil, 400},
		{"GET", "?date=", cookie, nil, 400},
		{"GET", "?days=7&source=capybara", cookie, nil, 200},
		{"GET", "", cookie, nil, 200},
	} {
		w := settingRequest(h, tc.c, usagePath+tc.query, tc.method, "", tc.headers)
		if w.Code != tc.want {
			t.Errorf("%s %s: %d %s", tc.method, tc.query, w.Code, w.Body)
		}
	}
}

func TestProxyTrafficLiveAndUnavailable(t *testing.T) {
	h, r, cookie := newCleanupAPI(t)
	now, err := r.LocalTime(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const sub = "s0000000000000001"
	snap := proxy.TrafficSnapshot{Epoch: "e", Enabled: true, Subscriptions: map[string]string{sub: "家庭"},
		Counts: []proxy.TrafficCount{{Source: trafficMAC, Subscription: sub, Upload: 2, Download: 8}}}
	if err := traffic.CaptureProxy(t.Context(), h.db, now.Add(-time.Hour), snap); err != nil {
		t.Fatal(err)
	}
	f := &proxyFixture{usage: snap}
	h.proxy = f
	f.usage.Counts[0].Upload++
	read := func() traffic.ProxyUsage {
		t.Helper()
		w := settingRequest(h, cookie, usagePath+"?days=7&source="+trafficMAC+"&subscription="+sub+"&date="+now.Format(time.DateOnly), "GET", "", nil)
		var result traffic.ProxyUsage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || strings.Contains(w.Body.String(), "private") || result.Features == nil ||
			len(result.Devices) != 1 || len(result.Subscriptions) != 1 || result.Subscriptions[0].Name != "家庭" {
			t.Fatal(w.Code, w.Body)
		}
		return result
	}
	if v := read(); v.History.Totals[0] != (openwrt.Traffic{Upload: 3, Download: 8}) || v.Reason != "" {
		t.Fatal(v)
	}
	f.usageErr = errors.New("private")
	h.proxyReads.clear()
	if v := read(); v.Reason == "" || v.History.States[0] != "incomplete" || v.Devices[0].Upload != 2 {
		t.Fatal(v)
	}
}

type proxyTrafficFixture struct {
	proxyFixture
	reads atomic.Int64
}

func (p *proxyTrafficFixture) Traffic(ctx context.Context) (proxy.TrafficSnapshot, error) {
	p.reads.Add(1)
	return p.proxyFixture.Traffic(ctx)
}

func TestProxyTrafficSharedRead(t *testing.T) {
	h, r, cookie := newCleanupAPI(t)
	f := &proxyTrafficFixture{}
	f.usage = proxy.TrafficSnapshot{Epoch: "e", Enabled: true, Counts: []proxy.TrafficCount{
		{Source: "test", Subscription: "s0000000000000001", Name: "家用", Upload: 10},
	}}
	h.proxy = f
	var wg sync.WaitGroup
	for _, query := range []string{"", "?days=30", "?source=capybara", "?subscription=s0000000000000001"} {
		wg.Go(func() {
			w := settingRequest(h, cookie, usagePath+query, "GET", "", nil)
			var got traffic.ProxyUsage
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.History.Totals[0].Upload != 10 {
				t.Errorf("read: %d %s", w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	stored, err := h.db.ProxyTrafficHistory(t.Context(), "2020-01-01")
	if err != nil || !stored.Observed.IsZero() || f.reads.Load() != 1 {
		t.Fatal(stored, err, f.reads.Load())
	}
	now, _ := r.LocalTime(t.Context())
	if _, err := h.proxyReads.read(t.Context(), now.Add(time.Second), f); err != nil || f.reads.Load() != 2 {
		t.Fatal(err, f.reads.Load())
	}
	h.proxyResult(nil)
	if _, err := h.proxyReads.read(t.Context(), now.Add(time.Second), f); err != nil || f.reads.Load() != 3 {
		t.Fatal(err, f.reads.Load())
	}
}

func TestProxyTrafficStopSavesFinalUsage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, r, cookie := newCleanupAPI(t)
		now, err := r.LocalTime(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		const sub = "s0000000000000001"
		f := &proxyTimeoutFixture{}
		f.usage = proxy.TrafficSnapshot{Epoch: "e", Enabled: true, Subscriptions: map[string]string{sub: "家用"},
			Counts: []proxy.TrafficCount{{Source: trafficMAC, Subscription: sub, Upload: 5}}}
		if err := traffic.CaptureProxy(t.Context(), h.db, now.Add(-time.Minute), f.usage); err != nil {
			t.Fatal(err)
		}
		f.usage.Enabled = false
		f.usage.Counts[0].Upload = 9
		h.proxy = f
		body := `{"action":"stop","revision":"` + openwrt.Revision("proxy") + `"}`
		w := settingRequest(h, cookie, proxyPath, "POST", body, archiveHeaders)
		synctest.Wait()
		stored, err := h.db.ProxyTrafficHistory(t.Context(), now.Format(time.DateOnly))
		if w.Code != 202 || err != nil || stored.Enabled || !stored.Observed.Equal(now) || len(stored.Baseline) != 1 {
			t.Fatal(w.Code, stored, err)
		}
		for _, value := range stored.Baseline {
			if value.Upload != 9 {
				t.Fatal(value)
			}
		}
	})
}
