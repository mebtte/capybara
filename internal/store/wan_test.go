package store

import (
	"context"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestWANHistoryAtomic(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openStore(t, path)
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.FixedZone("", 8*3600))
	counts := TrafficCounts{Upload: math.MaxUint64, Download: 1 << 63}
	want := WANHistory{
		Base: WANBaseline{Started: at, Observed: at, BootID: "edd10bea-baea-46f3-b87c-a980c05a410c",
			Device: "eth1", IfIndex: 1, TrafficCounts: counts},
		Daily: map[string]WANDay{"2026-12-22": {TrafficCounts: counts}},
	}
	if err := db.UpdateWAN(ctx, "2026-12-22", func(h *WANHistory) bool { *h = want; return true }); err != nil {
		t.Fatal(err)
	}
	// 故障发生在写入日统计和删除过期记录之后, 整个事务必须回滚.
	if _, err := db.db.ExecContext(ctx, `CREATE TRIGGER fail_wan BEFORE INSERT ON wan_baseline BEGIN SELECT RAISE(ABORT,'interrupted'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateWAN(ctx, "2026-12-23", func(h *WANHistory) bool {
		h.Daily["2026-12-23"] = WANDay{Incomplete: true}
		h.Base.Observed = h.Base.Observed.AddDate(0, 0, 1)
		return true
	}); err == nil {
		t.Fatal("expected write interruption")
	}
	db = openStore(t, path)
	if _, err := db.db.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	got, err := db.WANHistory(ctx)
	if err != nil || !got.Base.Started.Equal(want.Base.Started) || !got.Base.Observed.Equal(want.Base.Observed) {
		t.Fatal(got, err)
	}
	// RFC3339 持久化保留本地偏移, Go 的时区对象可能使用系统默认时区.
	if got.Base.Started.Format(time.RFC3339) != want.Base.Started.Format(time.RFC3339) {
		t.Fatal(got.Base)
	}
	got.Base.Started, got.Base.Observed = at, at
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	if _, err := db.WANHistory(cancelledWANContext(ctx)); err == nil {
		t.Fatal("expected cancellation")
	}
}

func cancelledWANContext(ctx context.Context) context.Context {
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	return cancelled
}
