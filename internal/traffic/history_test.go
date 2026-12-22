package traffic

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

const (
	macA       = "02:00:00:00:00:01"
	macB       = "02:00:00:00:00:02"
	ninetyDays = 4
)

type historySource struct {
	now   time.Time
	daily bool
	days  []string
	rows  map[string]map[string]openwrt.Traffic
	err   map[string]error
	mu    sync.Mutex
	calls map[string]int
}

func fixture() *historySource {
	return &historySource{
		now:   time.Date(2024, 3, 2, 7, 59, 59, 0, time.FixedZone("CST", 8*3600)),
		daily: true,
		rows:  map[string]map[string]openwrt.Traffic{"": {macA: {Upload: 1, Download: 2}}},
		err:   map[string]error{},
		calls: map[string]int{},
	}
}

func (s *historySource) CommitTraffic(context.Context, string, string, openwrt.Traffic) error {
	return nil
}
func (s *historySource) TrafficDaily(context.Context) (bool, error) {
	return s.daily, s.err["daily"]
}
func (s *historySource) LocalTime(context.Context) (time.Time, error) {
	return s.now, s.err["time"]
}
func (s *historySource) TrafficFiles(context.Context) (openwrt.TrafficFiles, error) {
	return openwrt.TrafficFiles{Days: s.days}, s.err["days"]
}
func (s *historySource) TrafficDay(_ context.Context, day string) (map[string]openwrt.Traffic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[day]++
	return s.rows[day], s.err[day]
}

func waitScan(t *testing.T, h *History) {
	t.Helper()
	h.mu.Lock()
	done := h.done
	h.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("archive worker blocked")
		}
	}
}

// 首次请求触发后台归档读取, 下一次实时采样携带已完成的汇总结果.
func sampled(t *testing.T, h *History, s *historySource, mac string) (Report, error) {
	t.Helper()
	if _, err := h.Report(t.Context(), s, mac); err != nil {
		return Report{}, err
	}
	waitScan(t, h)
	return h.Report(t.Context(), s, mac)
}

func TestHistoryPeriods(t *testing.T) {
	s := fixture()
	// 路由器当地 07:59:59 仍在前一天 08:00 开始的周期, 跨越闰日.
	current := time.Date(2024, 3, 1, 8, 0, 0, 0, s.now.Location())
	for i, age := range []int{1, 2, 3, 6, 7, 29, 30, 89, 90, 365} {
		day := current.AddDate(0, 0, -age).Format(time.DateOnly)
		s.days = append(s.days, day)
		value := uint64(2 << i)
		s.rows[day] = map[string]openwrt.Traffic{macA: {Upload: value, Download: value * 2}, macB: {Upload: 100}}
	}
	s.days = append(s.days, "2024-02-29", "2024-03-01", "2024-03-02", "bad")
	h := new(History)
	report, err := sampled(t, h, s, macA)
	if err != nil || report.MAC != macA || report.Start.Format(time.RFC3339) != "2024-03-01T08:00:00+08:00" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	for i, want := range []uint64{1, 7, 31, 127, 511} {
		if report.Totals[i] != (openwrt.Traffic{Upload: want, Download: 2 * want}) {
			t.Errorf("period %d=%+v", i, report.Totals[i])
		}
	}
	if s.calls[s.days[8]] != 0 || s.calls[s.days[9]] != 0 || len(s.calls) != 9 || s.calls["2024-02-29"] != 1 {
		t.Fatalf("reads=%v", s.calls)
	}
	second, err := h.Report(t.Context(), s, macB)
	if err != nil || second.Totals[0].Upload != 0 || second.Totals[4].Upload != 800 || s.calls["2024-02-29"] != 1 {
		t.Fatalf("second report=%+v err=%v", second, err)
	}
}

func TestHistoryCache(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-29", "2024-03-01"}
	s.rows["2024-02-29"] = map[string]openwrt.Traffic{macA: {Upload: 10}}
	s.rows["2024-03-01"] = map[string]openwrt.Traffic{macA: {Upload: 20}}
	h := new(History)
	check := func(want uint64, reads int) {
		t.Helper()
		report, err := sampled(t, h, s, macA)
		if err != nil || report.Totals[4].Upload != want || s.calls["2024-02-29"] != reads {
			t.Fatalf("report=%+v reads=%v err=%v", report, s.calls, err)
		}
	}
	check(11, 1)
	s.rows[""][macA] = openwrt.Traffic{Upload: 5}
	check(15, 1)
	s.now = s.now.Add(time.Second)
	check(35, 2)
	s.now = s.now.In(time.FixedZone("west", -7*3600))
	check(15, 3)
	h.cache.expires = time.Now().Add(-time.Minute)
	s.rows["2024-02-29"][macA] = openwrt.Traffic{Upload: 11}
	check(16, 4)
}

func TestHistoryConcurrent(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-28"}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 10}}
	h := new(History)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			report, err := h.Report(t.Context(), s, macA)
			if err != nil || report.Totals[0].Upload != 1 || (report.States[4] == ready && report.Totals[4].Upload != 11) {
				t.Errorf("report=%+v err=%v", report, err)
			}
		})
	}
	wg.Wait()
	waitScan(t, h)
	if s.calls[""] != 20 || s.calls[s.days[0]] != 1 {
		t.Fatalf("reads=%v", s.calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Report(ctx, s, macA); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestHistoryErrors(t *testing.T) {
	s := fixture()
	h := new(History)
	s.daily = false
	if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, ErrNotDaily) || len(s.calls) != 0 {
		t.Fatalf("daily: %v", err)
	}
	s.daily = true
	s.days = []string{"2024-02-27", "2024-02-28"}
	want := errors.New("read failed")
	for _, key := range []string{"daily", "time", ""} {
		s.err[key] = want
		if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, want) {
			t.Fatalf("read %q: %v", key, err)
		}
		delete(s.err, key)
	}
	if _, err := sampled(t, h, s, macA); err != nil || s.calls["2024-02-27"] != 1 {
		t.Fatalf("retry: %v, calls=%v", err, s.calls)
	}
}

func TestHistoryOverflow(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-15", "2024-02-14"}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Download: math.MaxUint64}}
	for _, increment := range []uint64{0, 1} {
		s.rows[s.days[1]] = map[string]openwrt.Traffic{macA: {Download: increment}}
		h := new(History)
		r, err := sampled(t, h, s, macA)
		if err != nil || r.Totals[0].Download != 2 || r.States != [5]string{ready, ready, ready, incomplete, incomplete} {
			t.Fatalf("overflow affected other windows: %+v %v", r, err)
		}
		other, err := h.Report(t.Context(), s, macB)
		if err != nil || other.States[4] != ready {
			t.Fatalf("overflow affected another MAC: %+v %v", other, err)
		}
	}
}

func TestHistoryInvalidate(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-29"}
	h := new(History)
	report, err := sampled(t, h, s, macA)
	if err != nil || report.Totals[4].Upload != 1 {
		t.Fatalf("initial: %+v, %v", report, err)
	}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 10}}
	h.Invalidate()
	report, err = sampled(t, h, s, macA)
	if err != nil || report.Totals[4].Upload != 11 {
		t.Fatalf("after invalidate: %+v, %v", report, err)
	}
}

// 已缓存一次历史后, 进程和 UCI 发生偏离. 外部直接修复也应立即使用新目录的读数.
func TestHistoryRuntimeMismatch(t *testing.T) {
	const day = "2024-02-29"
	for _, key := range []string{"daily", "", "days", day} {
		t.Run("mismatch_"+key, func(t *testing.T) {
			s, h := fixture(), new(History)
			defer h.Stop()
			s.days = []string{day}
			s.rows[day] = map[string]openwrt.Traffic{macA: {Upload: 10}}
			if report, err := sampled(t, h, s, macA); err != nil || report.Totals[4].Upload != 11 {
				t.Fatal(report, err)
			}
			s.err[key] = openwrt.ErrNLBWMismatch
			if key == "days" || key == day {
				h.cache.expires = time.Now().Add(-time.Minute)
				if _, err := h.Report(t.Context(), s, macA); err != nil {
					t.Fatal(err)
				}
				waitScan(t, h)
			} else if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, openwrt.ErrNLBWMismatch) {
				t.Fatal(err)
			}
			if h.cache != nil {
				t.Fatal("stale archive cache")
			}
			delete(s.err, key)
			s.rows[day][macA] = openwrt.Traffic{Upload: 30}
			if report, err := sampled(t, h, s, macA); err != nil || report.Totals[4].Upload != 31 {
				t.Fatal(report, err)
			}
		})
	}
}
