package traffic

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func wanSample() openwrt.WANObservation {
	return openwrt.WANObservation{
		At:     time.Date(2026, 12, 31, 21, 5, 0, 0, time.FixedZone("", 8*3600)),
		BootID: "9b4a027e-4082-4187-b3f8-467a24cff93a", Device: "eth1", IfIndex: 4, Up: true,
		Traffic: openwrt.Traffic{Upload: 100, Download: 300},
	}
}

func saveWAN(t *testing.T, db *store.Store, o openwrt.WANObservation) {
	t.Helper()
	if err := captureWAN(t.Context(), db, o); err != nil {
		t.Fatal(err)
	}
}

func readWANReport(t *testing.T, db *store.Store, o openwrt.WANObservation) Report {
	t.Helper()
	r, err := reportWAN(t.Context(), db, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWANReportReadOnly(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wan.db"))
	o := wanSample()
	first := o.At
	if r := readWANReport(t, db, o); r.States[0] != loading || r.Daily[0].State != loading {
		t.Fatal(r)
	}
	saveWAN(t, db, o)
	o.At = o.At.Add(25 * time.Minute)
	o.Traffic.Download += 75
	want := openwrt.Traffic{Download: 75}
	r := readWANReport(t, db, o)
	if r.MAC != "" || r.Start.Format(time.RFC3339) != "2026-12-31T00:00:00+08:00" ||
		r.ResetAt == nil || !r.ResetAt.Equal(first) || len(r.Daily) != 1 || r.Daily[0].Traffic != want {
		t.Fatal(r)
	}
	for i, state := range r.States {
		if state != ready || r.Totals[i] != want {
			t.Fatal(r)
		}
	}
	h, err := db.WANHistory(ctx)
	if err != nil || !h.Base.Observed.Equal(first) || h.Base.Download != 300 || h.Daily[r.Daily[0].Date].Download != 0 {
		t.Fatal(h, err)
	}
	if r, err := WANReport(ctx, db, o.At, openwrt.Interface{Up: true}); err != nil || r.States[0] != incomplete {
		t.Fatal(r, err)
	}
	saveWAN(t, db, o)
	if got := readWANReport(t, db, o); !reflect.DeepEqual(got, r) {
		t.Fatal(got, r)
	}
}

func TestWANReportWindow(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wan.db"))
	o := wanSample()
	saveWAN(t, db, o)
	for i := range 95 {
		o.At = time.Date(2027, 1, 1+i, 0, 0, 2, 0, o.At.Location())
		o.Traffic.Upload++
		o.Traffic.Download += 2
		saveWAN(t, db, o)
		saveWAN(t, db, o)
	}
	h, err := db.WANHistory(t.Context())
	if err != nil || len(h.Daily) != historyDays {
		t.Fatal(err, len(h.Daily))
	}
	o.At = o.At.Add(time.Hour)
	o.Traffic.Upload++
	o.Traffic.Download += 2
	r := readWANReport(t, db, o)
	if len(r.Daily) != 90 || r.ResetAt != nil {
		t.Fatal(r)
	}
	for i, row := range r.Daily {
		if row.Date != o.At.AddDate(0, 0, -i).Format(time.DateOnly) || row.State != ready || row.Upload != 1 || row.Download != 2 {
			t.Fatal(i, row)
		}
	}
	for i, count := range []uint64{1, 3, 7, 30, 90} {
		if r.States[i] != ready || r.Totals[i] != (openwrt.Traffic{Upload: count, Download: 2 * count}) {
			t.Fatal(i, r.States, r.Totals)
		}
	}
}

func TestWANGaps(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wan.db"))
	o := wanSample()
	saveWAN(t, db, o)
	// 错过零点后下一次采集发生在两天后的凌晨. 起点, 终点及中间日期都缺少完整边界.
	o.At = o.At.Add(29 * time.Hour)
	o.Traffic.Upload += 50
	saveWAN(t, db, o)
	r := readWANReport(t, db, o)
	if len(r.Daily) != 3 || r.States[0] != incomplete {
		t.Fatal(r)
	}
	for _, row := range r.Daily {
		if row.State != incomplete {
			t.Fatal(row)
		}
	}
	o.At = time.Date(2027, 1, 3, 0, 0, 1, 0, o.At.Location())
	saveWAN(t, db, o)
	o.At = o.At.Add(time.Minute)
	o.Traffic.Upload += 25
	r = readWANReport(t, db, o)
	if r.States[0] != ready || r.Totals[0].Upload != 25 || r.States[1] != incomplete || r.Totals[1].Upload != 0 {
		t.Fatal(r)
	}
}

func TestWANReconnections(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wan.db"))
	o := wanSample()
	saveWAN(t, db, o)
	check := func(up, down uint64) {
		t.Helper()
		o.At = o.At.Add(time.Minute)
		saveWAN(t, db, o)
		r := readWANReport(t, db, o)
		if r.States[0] != ready || r.Totals[0] != (openwrt.Traffic{Upload: up, Download: down}) {
			t.Fatal(r)
		}
	}
	o.Traffic.Upload += 25
	check(25, 0)
	o.Up = false
	check(25, 0)
	o.Up, o.Device = true, "eth-renamed"
	o.Traffic.Download += 10
	check(25, 10)
	o.Traffic = openwrt.Traffic{Upload: 4, Download: 320}
	check(29, 20)
	o.IfIndex++
	o.Traffic = openwrt.Traffic{Upload: 1, Download: 3}
	check(30, 23)
	o.Device, o.IfIndex, o.Traffic = "eth2", 8, openwrt.Traffic{Upload: 3000}
	check(30, 23)
	o.Traffic.Upload++
	check(31, 23)
	o.BootID, o.Up = "a7af9956-c9ea-490a-aa52-5e7764ad9a28", false
	check(31, 23)
	o.Up, o.Traffic = true, openwrt.Traffic{Upload: 9, Download: 18}
	check(40, 41)
}

func TestWANConcurrentCapture(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "wan.db")
	db, other := openArchive(t, path), openArchive(t, path)
	first := wanSample()
	saveWAN(t, db, first)
	latest := first
	latest.At = latest.At.Add(30 * time.Minute)
	latest.Traffic.Upload += 42
	// 模拟服务与定时任务在同一小时反复采集, 包括迟到的较早读数.
	done := make(chan error, 8)
	for i := range cap(done) {
		go func() {
			if i%2 == 0 {
				done <- captureWAN(ctx, db, first)
			} else {
				done <- captureWAN(ctx, other, latest)
			}
		}()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	r := readWANReport(t, db, latest)
	if r.Totals[0].Upload != 42 {
		t.Fatal(r)
	}
}

func TestWANOverflow(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wan.db"))
	o := wanSample()
	o.Traffic.Upload = 0
	saveWAN(t, db, o)
	o.At = o.At.Add(time.Minute)
	o.Traffic.Upload = math.MaxUint64
	saveWAN(t, db, o)
	o.At = o.At.Add(time.Minute)
	o.Traffic.Upload = 1
	if r := readWANReport(t, db, o); r.States[0] != incomplete || r.Totals[0].Upload != 0 {
		t.Fatal(r)
	}
}

func TestWANClockRollback(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "wan.db"))
	o := wanSample()
	saveWAN(t, db, o)
	o.At = time.Date(2027, 1, 1, 0, 0, 2, 0, o.At.Location())
	o.Traffic.Download += 42
	saveWAN(t, db, o)
	before, err := db.WANHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟启动时未校时, 以及切换时区后绝对时刻增加但日期倒退.
	for _, at := range []time.Time{o.At.AddDate(-2, 0, 0), o.At.Add(time.Hour).UTC()} {
		old := o
		old.At, old.Traffic = at, openwrt.Traffic{}
		saveWAN(t, db, old)
		if r := readWANReport(t, db, old); r.States[0] != incomplete {
			t.Fatal(r)
		}
		after, err := db.WANHistory(ctx)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatal(after, err)
		}
	}
	o.At = o.At.Add(time.Hour)
	o.Traffic.Download++
	saveWAN(t, db, o)
	if r := readWANReport(t, db, o); r.Totals[0].Download != 1 || r.Totals[1].Download != 43 {
		t.Fatal(r)
	}
}
