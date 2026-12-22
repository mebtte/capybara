package traffic

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type delayedCalendarSource struct {
	*historySource
	failed bool
}

func (s *delayedCalendarSource) TrafficDay(ctx context.Context, date string) (map[string]openwrt.Traffic, error) {
	if date != "" && !s.failed {
		s.failed = true
		return nil, ErrArchiveRead
	}
	return s.historySource.TrafficDay(ctx, date)
}

func TestCalendarRetryAndMissingDevice(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "db", "traffic.db"))
	s := &delayedCalendarSource{historySource: fixture()}
	s.now = midnight(s.now)
	if err := CaptureDevices(ctx, s, db); err != nil {
		t.Fatal(err)
	}
	// 第一台设备的计数在两个周期中都消失. 第二台设备在换日前后都有流量.
	s.now = s.now.AddDate(0, 0, 1)
	s.rows["2024-03-01"] = map[string]openwrt.Traffic{macB: {Upload: 8}}
	s.rows[""] = map[string]openwrt.Traffic{macB: {Upload: 12}}
	if err := CaptureDevices(ctx, s, db); err != nil || !s.failed || s.calls[""] != 2 {
		t.Fatal(s.calls, err)
	}
	h := History{Resets: db}
	defer h.Stop()
	for _, mac := range []string{macA, macB} {
		r, err := sampled(t, &h, s.historySource, mac)
		if err != nil || len(r.Daily) != 2 || r.States[0] != ready {
			t.Fatalf("%+v, %v", r, err)
		}
		if mac == macA && (r.Daily[1].State != incomplete || r.States[1] != incomplete) {
			t.Fatal(r)
		}
		if mac == macB && (r.Daily[1].Upload != 20 || r.States[1] != ready || r.Totals[1].Upload != 20) {
			t.Fatal(r)
		}
	}
}

type concurrentCalendarReset struct{ *store.Store }

func (db concurrentCalendarReset) TrafficCalendar(ctx context.Context, first, mac string) (store.TrafficCalendar, error) {
	at := fixture().now
	if err := db.SetTrafficReset(ctx, mac, store.TrafficReset{At: at.Unix(), Day: cycleDate(at), Upload: 1}); err != nil {
		return store.TrafficCalendar{}, err
	}
	return db.Store.TrafficCalendar(ctx, first, mac)
}

func TestCalendarConcurrentReset(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "db", "traffic.db"))
	s := fixture()
	if err := CaptureDevices(t.Context(), s, db); err != nil {
		t.Fatal(err)
	}
	h := History{Resets: concurrentCalendarReset{db}}
	defer h.Stop()
	if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, errCycleChanged) {
		t.Fatalf("mixed sample after concurrent reset: %v", err)
	}
	s.now = s.now.Add(100 * time.Millisecond)
	s.rows[""][macA] = openwrt.Traffic{Upload: 4}
	next := History{Resets: db}
	defer next.Stop()
	if r, err := next.Report(t.Context(), s, macA); err != nil || r.Totals[0].Upload != 3 {
		t.Fatal(r, err)
	}
}
