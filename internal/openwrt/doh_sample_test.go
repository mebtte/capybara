package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/doh"
)

func TestDoHObservationRoundsAndFallbacks(t *testing.T) {
	h := dohHistory{Health: doh.Health{State: "running", Generation: "v1", CheckedAt: 615, ChangedAt: 605},
		Epoch: 605, Serial: 2, Recent: []dohRound{
			{At: 605, ChangedAt: 605, State: "running", Check: true, Successes: 2, LatencyMS: 50},
			{At: 615, ChangedAt: 605, State: "running", Check: true},
		},
	}
	s, rows := h.sample(620, model.DoHState{}, nil, "")
	if len(rows) != 1 || rows[0].At != 600 || !rows[0].DoH || rows[0].Checks != 2 || rows[0].Healthy != 1 ||
		rows[0].LatencyMS != 50 || rows[0].LatencyCount != 2 || rows[0].Upstream {
		t.Fatal(rows)
	}
	// 一个周期内两次进入回退. 接口变化引发的切换保留时间, 仅实际探测增加轮次.
	h.CheckedAt, h.ChangedAt, h.Serial = 670, 670, 7
	h.Recent = append(h.Recent,
		dohRound{At: 630, ChangedAt: 605, State: "running", Check: true},
		dohRound{At: 640, ChangedAt: 640, State: "fallback", Check: true},
		dohRound{At: 661, ChangedAt: 661, State: "failed"},
		dohRound{At: 663, ChangedAt: 663, State: "fallback"},
		dohRound{At: 670, ChangedAt: 670, State: "running", Check: true, Successes: 1, LatencyMS: 12},
	)
	s, rows = h.sample(680, s, nil, "")
	if len(rows) != 2 || rows[0].At != 600 || rows[0].Checks != 2 || rows[0].Healthy != 0 || rows[0].Fallbacks != 1 ||
		rows[0].FallbackSeconds != 20 || rows[1].At != 660 || rows[1].Checks != 1 || rows[1].Healthy != 1 ||
		rows[1].Fallbacks != 1 || rows[1].FallbackSeconds != 8 || rows[1].LatencyMS != 12 || rows[1].LatencyCount != 1 {
		t.Fatal(rows)
	}
	if _, rows := h.sample(680, s, nil, ""); len(rows) != 0 {
		t.Fatal("repeated sample", rows)
	}
	if _, rows := h.sample(690, s, nil, ""); len(rows) != 1 || rows[0].Checks != 0 || rows[0].Fallbacks != 0 || rows[0].FallbackSeconds != 0 {
		t.Fatal("recounted recent checks", rows)
	}
}

func TestDoHUpstreamContinuity(t *testing.T) {
	h := dohHistory{Health: doh.Health{State: "running", Generation: "v1", CheckedAt: 600, ChangedAt: 400}}
	counters := []model.DoHCounter{{Queries: 10, Errors: 5}, {Queries: 200, Errors: 1}}
	first, _ := h.sample(602, model.DoHState{}, counters, "")
	current := []model.DoHCounter{{Queries: 18, Errors: 6}, {Queries: 300, Errors: 1}}
	h.CheckedAt = 659
	_, rows := h.sample(662, first, current, "")
	if len(rows) != 1 || rows[0].At != 600 || !rows[0].Upstream || rows[0].Requests != 108 || rows[0].Failures != 1 {
		t.Fatal(rows)
	}
	// 即使其他上游的增长超过计数器清零前的值, 也要识别单个上游的重启.
	for _, change := range []struct {
		ns int64
		h  dohHistory
		q  []model.DoHCounter
	}{
		{662, h, nil},
		{662, h, current[:1]},
		{662, h, []model.DoHCounter{{Queries: 1}, current[1]}},
		{662, h, []model.DoHCounter{{Queries: 18, Errors: 1}, current[1]}},
		{800, h, current},
		{662, dohHistory{Health: h.Health, Epoch: 620}, current},
		{662, dohHistory{Health: doh.Health{Generation: "v2", State: "running", CheckedAt: 655}}, current},
	} {
		next, rows := change.h.sample(change.ns, first, change.q, "")
		for _, row := range rows {
			if row.Upstream || row.Requests != 0 || row.Failures != 0 {
				t.Fatal(change, row)
			}
		}
		if len(next.Counters) != len(change.q) {
			t.Fatal(next)
		}
	}
}

func TestDoHSampleLegacyAndMissing(t *testing.T) {
	f := newDoHFixture(t, false)
	sample := func(at int64, state model.DoHState) (model.DoHState, []model.Minute) {
		t.Helper()
		next, rows, err := f.SampleDoH(t.Context(), time.Unix(at, 0), state)
		if err != nil {
			t.Fatal(err)
		}
		return next, rows
	}
	if _, rows := sample(600, model.DoHState{}); len(rows) != 0 {
		t.Fatal(rows)
	}
	config := doh.Default()
	config.Enabled = true
	config.Providers = config.Providers[:2]
	settings := dohSettings{Config: config, Original: f.dns, Generation: Revision(config)}
	raw, _ := json.Marshal(settings)
	if err := f.dohPublish(dohFile, "", string(raw)); err != nil {
		t.Fatal(err)
	}
	h := doh.Health{Generation: settings.Generation, State: "fallback", CheckedAt: 635, ChangedAt: 625,
		Results: []doh.Result{{Reason: "timeout"}, {LatencyMs: 8}}}
	write := func() {
		data, _ := json.Marshal(h)
		f.write(dohHealth, string(data))
	}
	write()
	s, rows := sample(640, model.DoHState{})
	if len(rows) != 1 || rows[0].Fallbacks != 1 || rows[0].FallbackSeconds != 15 || rows[0].LatencyMS != 8 || rows[0].Healthy != 1 {
		t.Fatal(rows)
	}
	s, rows = sample(670, s)
	if len(rows) != 2 || rows[0].Fallbacks != 0 || rows[0].FallbackSeconds != 20 || rows[1].FallbackSeconds != 10 || rows[0].Checks != 0 {
		t.Fatal(rows)
	}
	h.State, h.ChangedAt = "running", 678
	write()
	s, rows = sample(680, s)
	if len(rows) != 1 || rows[0].FallbackSeconds != 8 || rows[0].Checks != 0 || rows[0].Upstream {
		t.Fatal(rows)
	}
	data, _ := json.Marshal(s)
	if strings.Contains(string(data), "https") || strings.Contains(string(data), config.Providers[0].Name) {
		t.Fatal("resolver details persisted")
	}
	if _, rows := sample(850, s); len(rows) != 0 {
		t.Fatal("stale health", rows)
	}
	h.Generation = "old"
	write()
	if _, rows := sample(690, s); len(rows) != 0 {
		t.Fatal("wrong generation", rows)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := f.SampleDoH(ctx, time.Unix(690, 0), s); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
