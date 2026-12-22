package traffic

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type rolloverResetSource struct {
	*historySource
	boundary time.Time
}

// 查询开始时为上海时间 07:59:59, nlbwmon 返回计数时已切到 08:00 的新周期.
func (s *rolloverResetSource) TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error) {
	if day == "" && s.now.Before(s.boundary) {
		s.now = s.boundary
	}
	return s.historySource.TrafficDay(ctx, day)
}

func (s *rolloverResetSource) TrafficDevice(ctx context.Context, mac string) (openwrt.Traffic, bool, error) {
	rows, err := s.TrafficDay(ctx, "")
	row, present := rows[mac]
	return row, present, err
}

func TestReportRolloverKeepsReset(t *testing.T) {
	const mb = 1_000_000
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "traffic.db")
	db := openArchive(t, path)
	s := fixture()
	reset := store.TrafficReset{At: s.now.Add(-time.Hour).Unix(), Day: "2024-03-01", Download: 50 * mb}
	if err := db.SetTrafficReset(ctx, macA, reset); err != nil {
		t.Fatal(err)
	}
	s.days = []string{reset.Day}
	s.rows[reset.Day] = map[string]openwrt.Traffic{macA: {Download: 55 * mb}}
	s.rows[""][macA] = openwrt.Traffic{Download: 7 * mb}
	start := s.now.Add(time.Second)
	h := &History{Resets: db}
	r, err := h.Report(ctx, &rolloverResetSource{s, start}, macA)
	h.Stop()
	if err != nil || s.calls[""] != 2 || !r.Start.Equal(start) || r.States[0] != ready || r.Totals[0].Download != 7*mb {
		t.Errorf("new cycle: %+v, reads=%d, err=%v", r, s.calls[""], err)
	}
	if got, err := db.TrafficReset(ctx, macA); err != nil || got != reset {
		t.Errorf("changed reset: %+v, %v", got, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// 重新打开数据库后, 前一日重置后的 5 MB 加上当天的 7 MB.
	boot := &History{Resets: openArchive(t, path)}
	defer boot.Stop()
	r, err = sampled(t, boot, s, macA)
	if err != nil || r.States[ninetyDays] != ready || r.Totals[ninetyDays].Download != 12*mb {
		t.Fatalf("ninetyDays after restart: %+v, %v", r, err)
	}
}

func TestReportClockBeforeReset(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := &checkpointSource{historySource: fixture()}
	at := s.now
	for _, pending := range []bool{false, true} {
		reset := store.TrafficReset{At: at.Unix(), Day: "2024-03-01", Pending: pending}
		if !pending {
			reset.Upload = 50
		}
		if err := db.SetTrafficReset(ctx, macA, reset); err != nil {
			t.Fatal(err)
		}
		// 模拟路由器开机后尚未校时, 旧周期计数较小.
		s.now = at.Add(-24 * time.Hour)
		s.rows[""][macA] = openwrt.Traffic{Upload: 1}
		if _, err := h.Report(ctx, s, macA); err == nil || s.commits != 0 {
			t.Fatal("premature sample", err, s.commits)
		}
		if got, err := db.TrafficReset(ctx, macA); err != nil || got != reset {
			t.Fatal("changed reset", got, err)
		}
		s.now = at
		s.rows[""][macA] = openwrt.Traffic{Upload: 55}
		r, err := h.Report(ctx, s, macA)
		if err != nil || r.States[0] != ready {
			t.Fatal(r, err)
		}
		waitScan(t, h)
		if pending {
			if r.Totals[0].Upload != 0 || s.commits != 1 {
				t.Fatal(r, s.commits)
			}
		} else if r.Totals[0].Upload != 5 || s.commits != 0 {
			t.Fatal(r, s.commits)
		}
	}
}
