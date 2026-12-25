package dnsstats

import (
	"context"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
)

func TestDNSLocalCalendar(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		today string
		hours int64
	}{{"2026-03-09", 23}, {"2026-11-02", 25}, {"2027-01-01", 24}} {
		t.Run(tc.today, func(t *testing.T) {
			c, db := fixture(t)
			today, err := time.ParseInLocation(time.DateOnly, tc.today, zone)
			if err != nil {
				t.Fatal(err)
			}
			now := today.Add(12 * time.Hour)
			var rows []model.Minute
			for _, age := range []int{90, 89, 7, 6, 2, 1, 0} {
				rows = append(rows, model.Minute{At: today.AddDate(0, 0, -age).Unix(), Rules: true, Queries: 1, Blocked: 1,
					Hits:    map[string]uint64{"exact:test.example": 1},
					Domains: map[string]uint64{"ads.example": 1}, Devices: map[string]uint64{"192.0.2.10": 1}})
			}
			rows = append(rows, model.Minute{At: today.Unix() - 60, DoH: true, Checks: 3, Healthy: 2})
			if err := db.ArchiveDNS(t.Context(), now, rows); err != nil {
				t.Fatal(err)
			}
			for days, queries := range map[int]uint64{1: 1, 3: 3, 7: 4, 30: 5, 90: 6} {
				r := c.Report(t.Context(), db, now, days)
				last := days - 1
				if r.Warning != "" || r.Start != today || r.Points[last].At != today.Unix() || r.Points[last].DoH ||
					total(r.Points).Queries != queries || r.Hits["exact:test.example"] != queries {
					t.Fatalf("%d days: start %s total %v hits %v", days, r.Start, total(r.Points), r.Hits)
				}
				if days > 1 && (r.Points[last-1].Checks != 3 || r.Points[last].At-r.Points[last-1].At != tc.hours*3600) {
					t.Fatal("换日分界有误", days, r.Points[last-1:])
				}
				if days >= 7 && r.Points[last-3].Rules {
					t.Fatal("缺档日期应保留空缺")
				}
				checkDNSRank(t, r, queries)
			}
		})
	}
}

func TestDNSMidnightInsideArchiveHour(t *testing.T) {
	for _, offset := range []int{330, 345, -210} {
		c, db := fixture(t)
		ctx := t.Context()
		zero := time.Date(2027, 1, 1, 0, 0, 0, 0, time.FixedZone("local", offset*60))
		rows := []model.Minute{
			{At: zero.Unix() - 60, Rules: true, Queries: 5, Blocked: 2, Sources: map[string]uint64{"feed": 2},
				Domains: map[string]uint64{"ads.example": 2}, Devices: map[string]uint64{"192.0.2.10": 2}},
			{At: zero.Unix(), Rules: true, Queries: 7, Blocked: 1, Sources: map[string]uint64{"feed": 1},
				Domains: map[string]uint64{"ads.example": 1}, Devices: map[string]uint64{"192.0.2.10": 1}},
		}
		c.Rules = func(context.Context) (model.Snapshot, error) {
			return model.Snapshot{StartedAt: 1, Minutes: rows}, nil
		}
		if err := c.Collect(ctx, zero); err != nil {
			t.Fatal(err)
		}
		// 先读暂存, 再读整点归档并重复提交, 检查两天的计数和来源.
		for _, now := range []time.Time{zero, zero.Truncate(time.Hour).Add(66 * time.Minute)} {
			if now.After(zero) {
				if err := c.Collect(ctx, now); err != nil {
					t.Fatal(err)
				}
				if err := db.ArchiveDNS(ctx, now.Truncate(time.Hour), rows); err != nil {
					t.Fatal(err)
				}
			}
			day := c.Report(ctx, db, now, 1)
			three := c.Report(ctx, db, now, 3)
			if day.Points[0].Queries != 7 || day.Sources["feed"] != 1 || three.Points[1].Queries != 5 ||
				three.Points[2].Queries != 7 || three.Sources["feed"] != 3 {
				t.Fatal(offset, now, day.Points, three.Points, three.Sources)
			}
			checkDNSRank(t, day, 1)
			checkDNSRank(t, three, 3)
		}
	}
}
