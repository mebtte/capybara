package store

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
)

func readDNSHistory(t *testing.T, db *Store, step, end int64) []model.Minute {
	t.Helper()
	var got []model.Minute
	if err := db.ReadDNS(t.Context(), step, 0, end, func(v model.Minute) { got = append(got, v) }); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestDNSArchiveWindowsAndRetry(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "history.db"))
	const day = 86400
	const end = 20000 * day
	// 先归档前一个整点, 验证新一轮归档同时删除各粒度刚过期的记录.
	for _, until := range []int64{end - 3600, end, end} {
		var rows []model.Minute
		for at := until - 90*day; at < until; {
			rows = append(rows, model.Minute{
				At: at, Rules: true, Queries: 5, Blocked: 2, DoH: true, Checks: 2, Healthy: 1,
				LatencyMS: 12, LatencyCount: 1, Upstream: true, Requests: 4, Failures: 1,
				Sources: map[string]uint64{"manual": 2}, Hits: map[string]uint64{"exact:example.org": 2},
				Domains: map[string]uint64{"ads.example": 2}, Devices: map[string]uint64{"192.0.2.10": 2},
			})
			if at < until-day {
				at += 3600
			} else {
				at += 60
			}
		}
		// 正在进行的小时留在暂存中.
		rows = append(rows, model.Minute{At: until, Queries: 999})
		if err := db.ArchiveDNS(t.Context(), time.Unix(until, 0).UTC(), rows); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		step, keep, size int64
		count            uint64
	}{
		{60, 3600, 60, 1}, {300, day, 288, 5}, {3600, 90 * day, 2160, 60}, {day, 90 * day, 2160, 60},
	} {
		points := readDNSHistory(t, db, tc.step, end+3600)
		if int64(len(points)) != tc.size || points[0].At != end-tc.keep {
			t.Fatal(tc, len(points))
		}
		last := points[len(points)-1]
		if last.At != end-min(tc.step, 3600) || last.Queries != tc.count*5 || last.Checks != tc.count*2 ||
			last.Healthy != tc.count || last.LatencyMS != tc.count*12 || last.Requests != tc.count*4 ||
			last.Failures != tc.count || last.Sources["manual"] != tc.count*2 || last.Hits["exact:example.org"] != tc.count*2 {
			t.Fatal(tc, last)
		}
		if tc.step >= 3600 {
			if points[0].Domains["ads.example"] != 2 || points[0].Devices["192.0.2.10"] != 2 ||
				last.Domains["ads.example"] != tc.count*2 || last.Devices["192.0.2.10"] != tc.count*2 {
				t.Fatal("排行归档期限或计数有误", tc, points[0], last)
			}
		} else if len(last.Domains) != 0 || len(last.Devices) != 0 {
			t.Fatal("排行重复归档", tc, last)
		}
	}
}

func TestDNSArchiveLimitAndRollback(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "history.db"))
	const end = 20000 * 86400
	row := model.Minute{At: end - 3600, Rules: true, Queries: 5, Hits: map[string]uint64{"x": 1}}
	raw, _ := json.Marshal(row)
	row.Hits = map[string]uint64{strings.Repeat("x", dnsBucketLimit-len(raw)+1): 1}
	row.Domains = map[string]uint64{"ads.example": 1}
	row.Devices = map[string]uint64{"192.0.2.10": 1}
	if err := db.ArchiveDNS(t.Context(), time.Unix(end, 0).UTC(), []model.Minute{row}); err != nil {
		t.Fatal(err)
	}
	if got := readDNSHistory(t, db, 60, end); len(got) != 1 || got[0].Queries != 5 {
		t.Fatal(len(got))
	}
	if got := readDNSHistory(t, db, 3600, end); len(got) != 1 || got[0].Queries != 5 || len(got[0].Domains) != 0 || len(got[0].Devices) != 0 {
		t.Fatal("排行超限影响基础归档")
	}
	// 两个合法的分钟桶在合并到小时后超限, 分钟与 5 分钟的写入都应回滚.
	next := model.Minute{At: row.At + 300, Rules: true, Queries: 12, Hits: map[string]uint64{"y": 1}}
	row.Queries = 7
	if err := db.ArchiveDNS(t.Context(), time.Unix(end, 0).UTC(), []model.Minute{row, next}); !errors.Is(err, errDNSBucketLarge) {
		t.Fatal(err)
	}
	for _, step := range []int64{60, 300, 3600} {
		got := readDNSHistory(t, db, step, end)
		if len(got) != 1 || got[0].Queries != 5 {
			t.Fatal(step, len(got))
		}
	}
}

func TestPruneDNSWithoutNewSamples(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "history.db"))
	ctx := t.Context()
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	for _, age := range []int{91, 89} {
		at := now.AddDate(0, 0, -age)
		row := model.Minute{At: at.Unix(), Rules: true, Queries: 1, Blocked: 1,
			Domains: map[string]uint64{"ads.example": 1}, Devices: map[string]uint64{"192.0.2.10": 1}}
		if err := db.ArchiveDNS(ctx, at.Add(time.Hour), []model.Minute{row}); err != nil {
			t.Fatal(err)
		}
	}
	if rows := readDNSHistory(t, db, 3600, now.Unix()); len(rows) != 2 {
		t.Fatal(rows)
	}
	for range 2 {
		if err := db.PruneDNS(ctx, now); err != nil {
			t.Fatal(err)
		}
		rows := readDNSHistory(t, db, 3600, now.Unix())
		if len(rows) != 1 || rows[0].At != now.AddDate(0, 0, -89).Unix() || rows[0].Domains["ads.example"] != 1 || rows[0].Devices["192.0.2.10"] != 1 {
			t.Fatal(rows)
		}
	}
}

func TestDNSHistorySkipsDamagedBuckets(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "history.db"))
	const end = 20000 * 86400
	const start = end - 3600
	points := []model.Minute{{At: start, Queries: 4}, {At: end - 60, Queries: 9}}
	if err := db.ArchiveDNS(t.Context(), time.Unix(end, 0).UTC(), points); err != nil {
		t.Fatal(err)
	}
	compress := func(raw string) []byte {
		var buf bytes.Buffer
		w, err := flate.NewWriter(&buf, flate.BestSpeed)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	invalid, _ := json.Marshal(model.Minute{At: start + 360, Healthy: 3, Checks: 1})
	for i, data := range [][]byte{
		[]byte("broken"), make([]byte, dnsBucketLimit+1), compress(strings.Repeat(" ", dnsBucketLimit+1)),
		compress("{"), compress(`{"at":0}`), compress(string(invalid)),
	} {
		if _, err := db.db.Exec("INSERT INTO dns_history(step, at, data) VALUES(60, ?, ?)", start+(i+1)*60, data); err != nil {
			t.Fatal(err)
		}
	}
	var got []uint64
	err := db.ReadDNS(t.Context(), 60, start, end, func(row model.Minute) { got = append(got, row.Queries) })
	if !errors.Is(err, errDNSBucket) || !slices.Equal(got, []uint64{4, 9}) {
		t.Fatal(got, err)
	}
}
