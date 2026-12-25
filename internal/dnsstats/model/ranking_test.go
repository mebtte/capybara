package model

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

func TestLegacySnapshotKeepsBaseMinutes(t *testing.T) {
	const legacy = `{"StartedAt":123,"Since":60,"Token":"old","Minutes":[{"at":60,"rules":true,"queries":8,"blocked":2}],
		"Domains":[{"name":"ads.example","count":2}],"Devices":[{"name":"192.0.2.1","count":2}]}`
	var snapshot Snapshot
	if err := json.Unmarshal([]byte(legacy), &snapshot); err != nil || snapshot.StartedAt != 123 || len(snapshot.Minutes) != 1 {
		t.Fatal(snapshot, err)
	}
	minute := snapshot.Minutes[0]
	if minute.At != 60 || !minute.Rules || minute.Queries != 8 || minute.Blocked != 2 || len(minute.Domains)+len(minute.Devices) != 0 {
		t.Fatal(minute)
	}
}

func TestMinuteRankingsMerge(t *testing.T) {
	var minute Minute
	initial := make(map[string]uint64, MinuteDomainLimit-1)
	for i := range MinuteDomainLimit - 1 {
		initial[fmt.Sprintf("old%d.example", i)] = 1
	}
	minute.Add(Minute{Domains: initial, Devices: map[string]uint64{"192.0.2.1": 2}})
	minute.Add(Minute{
		Domains: map[string]uint64{"old0.example": 5, "new-a.example": 3, "new-b.example": 3, "new-c.example": 2},
		Devices: map[string]uint64{"192.0.2.1": 3},
	})
	if len(minute.Domains) != MinuteDomainLimit || minute.Devices["192.0.2.1"] != 5 || initial["old0.example"] != 1 || len(initial) != MinuteDomainLimit-1 {
		t.Fatal("分钟桶应在容量内合并两组样本, 原始样本保持独立")
	}
	want := []Ranking{{Name: "old0.example", Count: 6}, {Name: "new-a.example", Count: 3}}
	if got := TopRankings(minute.Domains, 2); !slices.Equal(got, want) {
		t.Fatalf("排行 %+v, 预期 %+v", got, want)
	}
}
