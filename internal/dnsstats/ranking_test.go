package dnsstats

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
)

func TestPeriodRankingOrderAndLimit(t *testing.T) {
	c, db := fixture(t)
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	counts := make(map[string]uint64)
	for i := range 30 {
		counts[fmt.Sprintf("%02d.example", i)] = 1
	}
	counts["29.example"] = 3
	row := model.Minute{At: now.Add(-time.Hour).Unix(), Rules: true, Queries: 32, Blocked: 32, Domains: counts}
	if err := db.ArchiveDNS(t.Context(), now, []model.Minute{row}); err != nil {
		t.Fatal(err)
	}
	r := c.Report(t.Context(), db, now, 1)
	want := []model.Ranking{{Name: "29.example", Count: 3}}
	for i := range 19 {
		want = append(want, model.Ranking{Name: fmt.Sprintf("%02d.example", i), Count: 1})
	}
	if !slices.Equal(r.Domains, want) {
		t.Fatal(r.Domains)
	}
}

func TestBoundedRankCountsAdmitLateFrequentName(t *testing.T) {
	var ranks rankTotals
	ranks.add(map[string]uint64{"a.example": 1, "b.example": 1, "c.example": 1}, 3)
	ranks.add(map[string]uint64{"late.example": 3}, 3)
	want := []model.Ranking{{Name: "late.example", Count: 3}, {Name: "a.example", Count: 1}, {Name: "b.example", Count: 1}}
	if got := ranks.top(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestLegacyDNSRankingsNeedTimeBuckets(t *testing.T) {
	c, db := fixture(t)
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	var snapshot model.Snapshot
	err := json.Unmarshal(fmt.Appendf(nil, `{"StartedAt":1,"Domains":[{"name":"undated.example","count":99}],"Devices":[{"name":"192.0.2.99","count":99}],"Minutes":[{"at":%d,"rules":true,"queries":5}]}`, now.Unix()), &snapshot)
	if err != nil {
		t.Fatal(err)
	}
	c.Rules = func(context.Context) (model.Snapshot, error) { return snapshot, nil }
	if err := c.Collect(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	r := c.Report(t.Context(), db, now, 1)
	if len(r.Domains) > 0 || len(r.Devices) > 0 || total(r.Points).Queries != 5 {
		t.Fatal(r)
	}
}
