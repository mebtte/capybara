package traffic

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func TestDailyReportWindow(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "daily.db"))
	src := retentionFixture(1, 90)
	start := cycleStart(src.now)
	// 89 天前到 2 天前由 SQLite 保存. 过期文件和过期 SQL 行都尚未清理.
	row := openwrt.Traffic{Upload: 1, Download: 2}
	src.rows[src.days[0]][macA] = row
	for age := 2; age <= 90; age++ {
		day := start.AddDate(0, 0, -age).Format(time.DateOnly)
		if err := db.ArchiveTrafficDay(ctx, day, "sample", map[string]store.TrafficCounts{macA: store.TrafficCounts(row)}); err != nil {
			t.Fatal(err)
		}
	}
	h := &History{Resets: db}
	defer h.Stop()
	r, err := sampled(t, h, src.historySource, macA)
	if err != nil || len(r.Daily) != 90 || src.calls[src.days[1]] != 0 {
		t.Fatal(err, len(r.Daily), src.calls)
	}
	for i, days := range []uint64{1, 3, 7, 30, 90} {
		if r.States[i] != ready || r.Totals[i] != (openwrt.Traffic{Upload: days, Download: 2 * days}) {
			t.Fatal(i, r.States, r.Totals)
		}
	}
	for i, day := range r.Daily {
		if day.State != ready || day.Date != start.AddDate(0, 0, -i).Format(time.DateOnly) || day.Traffic != row {
			t.Fatal(i, day)
		}
	}
	// 换日时旧记录随查询窗口移出, 独立于 cron 的实际触发时间.
	src.now = src.now.Add(time.Second)
	r, err = sampled(t, h, src.historySource, macA)
	if err != nil || len(r.Daily) != 89 || r.Totals[ninetyDays].Upload != 89 || r.Daily[0].Date != "2024-03-02" {
		t.Fatal(err, len(r.Daily), r.Totals)
	}
}

func TestDailyReportLegacyAndReset(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "daily.db"))
	src := retentionFixture(1, 4, 40)
	legacy := src.days[2]
	if err := db.ArchiveTrafficDay(ctx, legacy, "legacy", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneTraffic(ctx, "2024-02-01", []string{legacy}); err != nil {
		t.Fatal(err)
	}
	src.err[src.days[1]] = errors.New("unreadable")
	h := &History{Resets: db}
	defer h.Stop()
	r, err := sampled(t, h, src.historySource, macA)
	if err != nil || r.States != [5]string{ready, ready, incomplete, incomplete, incomplete} ||
		len(r.Daily) != 4 || r.Daily[1].State != ready || r.Daily[2].State != incomplete || r.Daily[3].State != unavailable {
		t.Fatal(r, err)
	}
	reset := store.TrafficReset{At: cycleStart(src.now).Add(-time.Hour).Unix(), Day: src.days[0], Upload: 1}
	if err := db.SetTrafficReset(ctx, macA, reset); err != nil {
		t.Fatal(err)
	}
	// 重置日只扣一次, 重置前的损坏日期和缺失旧明细均排除.
	r, err = sampled(t, h, src.historySource, macA)
	if err != nil || len(r.Daily) != 2 || r.Daily[1].Upload != 0 || r.Daily[1].Download != 2 ||
		r.States[ninetyDays] != ready || r.Totals[ninetyDays].Upload != 1 {
		t.Fatal(r, err)
	}
	if _, err := h.Reset(ctx, src, macA); err != nil {
		t.Fatal(err)
	}
	r, err = sampled(t, h, src.historySource, macA)
	if err != nil || len(r.Daily) != 1 || r.Daily[0].Traffic != (openwrt.Traffic{}) {
		t.Fatal(r, err)
	}
}
