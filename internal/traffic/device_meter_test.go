package traffic

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type meterFixture struct {
	*historySource
	snap    openwrt.DeviceMeter
	failure error
	reads   int
}

func (s *meterFixture) DeviceMeter(context.Context) (openwrt.DeviceMeter, error) {
	s.reads++
	return s.snap, s.failure
}
func newMeterFixture() *meterFixture {
	s := &meterFixture{historySource: fixture(), snap: openwrt.DeviceMeter{Epoch: "a", Rows: map[string]openwrt.DeviceCounts{}}}
	s.now = midnight(s.now).Add(20 * time.Hour)
	return s
}
func (s *meterFixture) capture(t *testing.T, db *store.Store) {
	t.Helper()
	if err := SampleDeviceMeter(t.Context(), s, db); err != nil {
		t.Fatal(err)
	}
}
func (s *meterFixture) window(t *testing.T, db *store.Store, mac string) *DeviceWindow {
	t.Helper()
	w, err := MeterWindow(t.Context(), s, db, mac)
	if err != nil || w == nil {
		t.Fatal("meter window", err)
	}
	return w
}
func meterRow(iu, id, lu, ld uint64) openwrt.DeviceCounts {
	return openwrt.DeviceCounts{Internet: openwrt.Traffic{Upload: iu, Download: id}, LAN: openwrt.Traffic{Upload: lu, Download: ld}}
}

func TestDeviceMeterDailyAndReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	db := openArchive(t, path)
	s := newMeterFixture()
	s.snap.Rows[macA] = meterRow(1, 2, 3, 4)
	s.capture(t, db)
	s.now = s.now.Add(time.Hour)
	s.snap.Rows[macA] = meterRow(11, 22, 33, 44)
	s.snap.Rows[macB] = meterRow(400, 0, 8, 4)
	check := func(db *store.Store, mac string, web, lan uint64) {
		t.Helper()
		w := s.window(t, db, mac)
		r := w.Reports(mac)
		for scope, want := range map[string]uint64{"trafficInternet": web, "trafficLAN": lan, "": web + lan} {
			row := map[string]*Report{"trafficInternet": r.Internet, "trafficLAN": r.LAN, "": &r.Report}[scope]
			list := s.window(t, db, "").SevenDays([]openwrt.Device{{MAC: macA}, {MAC: macB}}, scope)
			if got, ok := list[mac]; !ok || got != want || row.Totals[2].Upload+row.Totals[2].Download != want || row.States[2] != ready {
				t.Fatalf("%s %s want %d, list %v, report %+v", scope, mac, want, list, row)
			}
		}
	}
	check(db, macA, 30, 70)
	s.capture(t, db)
	s.capture(t, db)
	s.now = s.now.Add(3 * time.Hour)
	s.snap.Rows[macA] = meterRow(11, 24, 33, 44)
	s.capture(t, db)
	db = openArchive(t, path)
	s.now = s.now.Add(time.Hour)
	s.snap.Rows[macA] = meterRow(11, 24, 33, 47)
	check(db, macA, 32, 73)
	r := s.window(t, db, macA).Reports(macA)
	if len(r.Daily) != 2 || r.Daily[0].Download != 3 || r.Daily[1].Upload != 40 || r.Daily[1].Download != 62 {
		t.Fatal(r)
	}
	h := History{Resets: db}
	defer h.Stop()
	s.daily = false
	if handled, err := h.ResetMeter(t.Context(), s, db, macA); err != nil || !handled {
		t.Fatal(err)
	}
	check(db, macA, 0, 0)
	check(db, macB, 400, 12)
	s.snap.Rows[macA] = meterRow(18, 24, 33, 56)
	s.now = s.now.Add(time.Minute)
	check(db, macA, 7, 9)
	// 中断时保留已提交的增量, 恢复后按原基准续算.
	s.capture(t, db)
	s.failure = errors.New("unavailable")
	s.now = s.now.Add(time.Hour)
	r = s.window(t, db, macA).Reports(macA)
	if r.States[0] != incomplete || r.Totals[0].Upload != 7 || r.LAN.Totals[0].Download != 9 {
		t.Fatal(r)
	}
	if _, err := h.ResetMeter(t.Context(), s, db, macA); err == nil {
		t.Fatal("reset without counters")
	}
	s.failure = nil
	check(db, macA, 7, 9)
	s.snap.Epoch = "b"
	s.snap.Rows[macA] = meterRow(4, 0, 2, 0)
	s.capture(t, db)
	r = s.window(t, db, macA).Reports(macA)
	if r.States[0] != incomplete || r.Totals[0].Upload != 13 || r.Internet.Totals[0].Upload != 11 {
		t.Fatal(r)
	}
}

func TestDeviceMeterLegacyAndGap(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "db", "test.db"))
	s := newMeterFixture()
	s.now = midnight(s.now)
	if err := CaptureDevices(t.Context(), s, db); err != nil {
		t.Fatal(err)
	}
	s.now = s.now.Add(time.Hour)
	s.rows[""][macA] = openwrt.Traffic{Upload: 41, Download: 10}
	s.capture(t, db)
	s.now = s.now.Add(time.Hour)
	s.snap.Rows[macA] = meterRow(1, 2, 3, 4)
	r := s.window(t, db, macA).Reports(macA)
	if r.Totals[0] != (openwrt.Traffic{Upload: 44, Download: 14}) || r.Internet.Totals[0].Upload != 1 || r.LAN.Totals[0].Download != 4 {
		t.Fatalf("%+v", r)
	}
	s.capture(t, db)
	s.now = s.now.AddDate(0, 0, 1)
	s.snap.Rows[macA] = meterRow(2, 4, 6, 8)
	s.capture(t, db)
	r = s.window(t, db, macA).Reports(macA)
	if r.States[0] != incomplete || r.States[2] != incomplete || r.Totals[2].Upload != 44 || r.Daily[1].State != incomplete {
		t.Fatal(r)
	}
	s.now = s.now.AddDate(0, 0, 90)
	s.capture(t, db)
	h, err := db.DeviceMeterHistory(t.Context(), "2000-01-01", "")
	if err != nil || len(h.Incomplete) != 1 || len(h.Counts) != 1 {
		t.Fatal(h, err)
	}
}

func TestDeviceMeterRates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := openArchive(t, filepath.Join(t.TempDir(), "db", "test.db"))
		s := newMeterFixture()
		s.capture(t, db)
		h := new(History)
		defer h.Stop()
		read := func(scope string) map[string]Rate {
			out, err := h.DeviceRates(t.Context(), s, db, []string{macA}, scope)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		if len(read("")) != 0 {
			t.Fatal("unexpected first rate")
		}
		time.Sleep(2 * time.Second)
		s.snap.Rows[macA] = meterRow(10, 20, 30, 40)
		if read("trafficInternet")[macA].Download != 10 || read("trafficLAN")[macA].Upload != 15 ||
			read("")[macA] != (Rate{Upload: 20, Download: 30}) || s.reads != 3 {
			t.Fatal(h.meterRates, s.reads)
		}
		s.snap.Epoch = "new"
		time.Sleep(2 * time.Second)
		if len(read("")) != 0 {
			t.Fatal("rates crossed epoch")
		}
	})
}
