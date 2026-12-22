package proxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestSubscriptionUpdateHours(t *testing.T) {
	m := isolated(t)
	const raw = "https://example.org/nodes?token=private"
	for _, hours := range []int{1, 12, 24, 0} {
		submit(t, m, Command{Action: "subscription", Name: fmt.Sprint(hours), URL: raw, UpdateHours: &hours})
	}
	c, _, err := m.load()
	if err != nil {
		t.Fatal(err)
	}
	cfg := runtimeTemplate(t, c)
	providers := cfg["proxy-providers"].(map[string]any)
	for i, sub := range snapshotState(t, m).Subscriptions {
		want := []int{1, 12, 24, 0}[i]
		interval := providers["src-"+sub.ID].(map[string]any)["interval"]
		if sub.UpdateHours != want || sub.AutoUpdate != (want > 0) || sub.URL != "" || interval != float64(want*3600) {
			t.Fatal(sub, interval)
		}
		var data coreProvider
		if err := json.Unmarshal([]byte(`{"proxies":[{"Name":"`+sub.ID+`:node"}]}`), &data); err != nil {
			t.Fatal(err)
		}
		data.UpdatedAt = time.Unix(1700000000, 0)
		data.fill(&sub, data.UpdatedAt.Add(time.Duration(want)*time.Hour+5*time.Minute))
		if sub.Error != "" || want == 0 && sub.NextAt != 0 || want > 0 && sub.NextAt != sub.UpdatedAt+int64(want)*3600 {
			t.Fatal(sub)
		}
		data.fill(&sub, data.UpdatedAt.Add(time.Duration(want)*time.Hour+6*time.Minute))
		if (sub.Error != "") != (want > 0) {
			t.Fatal(sub)
		}
	}
	for _, provider := range cfg["rule-providers"].(map[string]any) {
		if provider.(map[string]any)["interval"] != float64(dailyInterval) {
			t.Fatal("订阅周期影响了分流规则更新")
		}
	}
}

func TestSubscriptionUpdateEdits(t *testing.T) {
	m := isolated(t)
	const raw = "https://reader:secret@example.org/list"
	submit(t, m, Command{Action: "subscription", Name: "原订阅", URL: raw})
	s := snapshotState(t, m).Subscriptions[0]
	if s.UpdateHours != 24 {
		t.Fatal(s)
	}
	one, twelve, manual := 1, 12, 0
	q := Command{Action: "subscription", ID: s.ID, Revision: s.Revision, Name: s.Name, UpdateHours: &one}
	submit(t, m, q)
	q.UpdateHours = &twelve
	if err := m.Execute(t.Context(), q, nil, nil); !errors.Is(err, ErrChanged) {
		t.Fatal("应拒绝过期周期", err)
	}
	q.Revision = snapshotState(t, m).Subscriptions[0].Revision
	submit(t, m, Command{Action: "subscription", Name: "其他", URL: "https://other.example.org"})
	submit(t, m, q)
	q.Name, q.UpdateHours = "改名", nil
	q.Revision = snapshotState(t, m).Subscriptions[0].Revision
	submit(t, m, q)
	c, _, err := m.load()
	if err != nil || c.Subscriptions[0].URL != raw || c.Subscriptions[0].UpdateHours != 12 {
		t.Fatal("应保留订阅凭据和周期", err)
	}
	q.Revision = snapshotState(t, m).Subscriptions[0].Revision
	for _, invalid := range []int{-1, 2, 6, 25, 3600} {
		q.UpdateHours = &invalid
		if err := m.Execute(t.Context(), q, nil, nil); !errors.Is(err, ErrInvalid) {
			t.Fatal(invalid, err)
		}
	}
	q.UpdateHours, q.AutoUpdate = &manual, new(bool)
	if err := m.Execute(t.Context(), q, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("应拒绝同时提交开关和周期", err)
	}
}

func TestSubscriptionLegacyHours(t *testing.T) {
	for _, tc := range []struct {
		fields string
		hours  int
	}{
		{`"autoUpdate":true`, 24}, {`"autoUpdate":false`, 0},
		{`"autoUpdate":true,"updateHours":6`, -1}, {`"autoUpdate":false,"updateHours":12`, -1},
	} {
		data := []byte(`{"secret":"` + randomHex(32) + `","subscriptions":[{"id":"s0123456789abcdef","url":"https://example.org",` + tc.fields + `}]}`)
		c, err := loadConfig(data)
		if tc.hours == -1 {
			if !errors.Is(err, ErrConflict) {
				t.Fatal(tc, err)
			}
			continue
		}
		if err != nil || c.Subscriptions[0].UpdateHours != tc.hours {
			t.Fatal(tc, err)
		}
	}
}
