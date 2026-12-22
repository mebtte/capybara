package traffic

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func TestCalendarSplitAndLegacy(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db", "traffic.db")
	db := openArchive(t, path)
	s := fixture()
	s.now = midnight(s.now)
	first := s.now
	s.rows[""][macA] = openwrt.Traffic{Download: 100, Upload: 20}
	if err := db.ArchiveTrafficDay(ctx, "2024-02-29", "old", map[string]store.TrafficCounts{macA: {Download: 500}}); err != nil {
		t.Fatal(err)
	}
	capture := func() {
		t.Helper()
		if err := CaptureDevices(ctx, s, db); err != nil {
			t.Fatal(err)
		}
	}
	capture()
	check := func(today, three openwrt.Traffic) {
		t.Helper()
		// 通过另一个数据库连接模拟 cron 与 Web 服务独立运行, 同时核对列表批量汇总.
		h := History{Resets: openArchive(t, path)}
		defer h.Stop()
		report, err := sampled(t, &h, s, macA)
		if err != nil || report.States[4] != ready || report.Totals[0] != today || report.Totals[1] != three || report.Totals[4] != three ||
			!report.Start.Equal(midnight(s.now)) || report.LegacyUntil == "" || report.Daily[len(report.Daily)-1].Download != 500 {
			t.Fatalf("at %v: %+v, %v", s.now, report, err)
		}
		values := h.SevenDayTotals(ctx, s, []openwrt.Device{{MAC: macA}, {MAC: macB}})
		if len(values) != 2 || values[macA] != report.Totals[2].Download+report.Totals[2].Upload || values[macB] != 0 {
			t.Fatal(s.now, values)
		}
	}
	s.now = first.Add(7 * time.Hour)
	s.rows[""][macA] = openwrt.Traffic{Download: 120, Upload: 23}
	capture()
	check(openwrt.Traffic{Download: 20, Upload: 3}, openwrt.Traffic{Download: 20, Upload: 3})
	// 北京时间 08:00 原生计数换日, 自然日汇总继续累加.
	s.now = first.Add(8 * time.Hour)
	s.days = []string{"2024-03-01"}
	s.rows[s.days[0]] = s.rows[""]
	s.rows[""] = map[string]openwrt.Traffic{macA: {Download: 7, Upload: 4}}
	check(openwrt.Traffic{Download: 27, Upload: 7}, openwrt.Traffic{Download: 27, Upload: 7})
	s.now = first.Add(24 * time.Hour)
	capture()
	s.now = s.now.Add(5 * time.Second)
	s.rows[""][macA] = openwrt.Traffic{Download: 11, Upload: 6}
	capture()
	check(openwrt.Traffic{Download: 4, Upload: 2}, openwrt.Traffic{Download: 31, Upload: 9})
}

func TestCalendarResetAndMissedMidnight(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "db", "traffic.db"))
	s := fixture()
	h := History{Resets: db}
	defer h.Stop()
	start := midnight(s.now)
	s.now = start
	capture := func() {
		t.Helper()
		if err := CaptureDevices(ctx, s, db); err != nil {
			t.Fatal(err)
		}
	}
	capture()
	s.now = start.Add(4 * time.Hour)
	s.rows[""][macA] = openwrt.Traffic{Upload: 11}
	if _, err := h.Reset(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	s.now = start.Add(9 * time.Hour)
	s.days = []string{"2024-03-01"}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 21}}
	s.rows[""] = map[string]openwrt.Traffic{macA: {Upload: 8}}
	r, err := sampled(t, &h, s, macA)
	if err != nil || r.Totals[0].Upload != 18 || r.ResetAt.Hour() != 4 {
		t.Fatal(r, err)
	}
	s.now = start.AddDate(0, 0, 1)
	capture()
	r, err = sampled(t, &h, s, macA)
	if err != nil || r.Totals[0].Upload != 0 || r.Totals[1].Upload != 18 {
		t.Fatal(r, err)
	}
	// 零点失败后整点补采, 跨日的两个分段均标为缺失, 历史日期仍可查看.
	s.now = start.AddDate(0, 0, 2)
	s.err[""] = errors.New("sample")
	if err = CaptureDevices(ctx, s, db); err == nil {
		t.Fatal("expected sample failure")
	}
	delete(s.err, "")
	s.now = s.now.Add(time.Hour)
	capture()
	r, err = sampled(t, &h, s, macA)
	if err != nil || r.States[0] != incomplete || r.Daily[1].State != incomplete || r.Daily[2].Upload != 18 {
		t.Fatal(r, err)
	}
	if totals := h.SevenDayTotals(ctx, s, []openwrt.Device{{MAC: macA}}); len(totals) > 0 {
		t.Fatal(totals)
	}
	s.now = start.AddDate(0, 0, 3)
	s.rows["2024-03-03"] = s.rows[""]
	capture()
	r, err = sampled(t, &h, s, macA)
	if err != nil || r.States[0] != ready || r.States[1] != incomplete {
		t.Fatal(r, err)
	}
}

func TestCalendarUTCRetention(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "db", "traffic.db"))
	s := fixture()
	start := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 95; i++ {
		s.now = start.AddDate(0, 0, i)
		s.rows[s.now.AddDate(0, 0, -1).Format(time.DateOnly)] = map[string]openwrt.Traffic{macA: {Upload: 10}}
		if err := CaptureDevices(ctx, s, db); err != nil {
			t.Fatal(err)
		}
	}
	cal, err := db.TrafficCalendar(ctx, "2000-01-01", "")
	if err != nil || len(cal.Days) != 90 {
		t.Fatal(len(cal.Days), err)
	}
	h := History{Resets: db}
	defer h.Stop()
	r, err := sampled(t, &h, s, macA)
	if err != nil || r.Totals[0].Upload != 1 || r.Totals[4].Upload != 891 || len(r.Daily) != 90 {
		t.Fatal(r, err)
	}
	// 列表和详情均包含当天实时值及之前 6 个完整自然日.
	values := h.SevenDayTotals(ctx, s, []openwrt.Device{{MAC: macA}})
	if r.States[2] != ready || values[macA] != 63 || values[macA] != r.Totals[2].Upload+r.Totals[2].Download {
		t.Fatal(values, r.Totals[2])
	}
}
