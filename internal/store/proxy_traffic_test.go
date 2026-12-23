package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestProxyTrafficAtomicWrite(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	ctx := t.Context()
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.FixedZone("", 28800))
	date := at.Format(time.DateOnly)
	key := ProxyTrafficKey{Source: "dns", Subscription: "s0000000000000001"}
	data := TrafficCounts{Upload: 12, Download: 1<<63 + 1}
	write := func(h *ProxyTrafficHistory) bool {
		h.Epoch, h.Enabled, h.Started, h.Observed = "a", true, at, at
		h.Subscriptions[key.Subscription] = ProxyTrafficLabel{Name: "家用"}
		h.Incomplete[date] = false
		h.Daily[date] = ProxyTrafficCounts{key: data}
		h.Baseline[key] = data
		return true
	}
	if _, err := db.db.Exec(`CREATE TRIGGER fail_proxy BEFORE INSERT ON proxy_traffic_baseline
		BEGIN SELECT raise(ABORT,'simulate interruption'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateProxyTraffic(ctx, date, write); err == nil {
		t.Fatal("expected failure")
	}
	for _, table := range []string{"baseline", "counts", "days", "subscriptions"} {
		var count int
		if err := db.db.QueryRow("SELECT count(*) FROM proxy_traffic_" + table).Scan(&count); err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
	if _, err := db.db.Exec("DROP TRIGGER fail_proxy"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateProxyTraffic(ctx, date, write); err != nil {
		t.Fatal(err)
	}
	h, err := db.ProxyTrafficHistory(ctx, date)
	if err != nil || h.Epoch != "a" || !h.Enabled || !h.Started.Equal(at) || !h.Observed.Equal(at) ||
		h.Subscriptions[key.Subscription].Name != "家用" || h.Daily[date][key] != data || h.Baseline[key] != data {
		t.Fatal(h, err)
	}
}
