package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsrules"
	"capybara/internal/dnsrules/platform"
)

func TestDNSRuleErrors(t *testing.T) {
	for _, test := range []struct {
		err, message error
		status       int
	}{
		{errors.Join(dnsconfig.ErrApply, platform.ErrConflict), platform.ErrConflict, 409},
		{dnsconfig.ErrStorage, dnsconfig.ErrStorage, 503},
		{dnsconfig.ErrApply, dnsconfig.ErrApply, 503},
	} {
		w := httptest.NewRecorder()
		dnsError(w, test.err)
		if w.Code != test.status || !strings.Contains(w.Body.String(), test.message.Error()) {
			t.Fatal(w.Code, w.Body)
		}
	}
}

type dnsDevice struct{ *fakeRouter }

func (d dnsDevice) SetDNSUpdates(context.Context, bool) error { return nil }

func TestDNSRulesAPI(t *testing.T) {
	device := dnsDevice{&fakeRouter{}}
	h := newHandler(t, device.fakeRouter).(*api)
	defer h.WaitForSetup()
	h.dns = dnsconfig.New(filepath.Join(t.TempDir(), "dns"), device, nil, func(context.Context, bool) error { return nil })
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	post := func(code int, body string) dnsconfig.State {
		t.Helper()
		w := settingRequest(h, c, dnsPath, "POST", body, archiveHeaders)
		if w.Code != code {
			t.Fatalf("got %d want %d: %s", w.Code, code, w.Body)
		}
		var state dnsconfig.State
		if code == 200 && json.Unmarshal(w.Body.Bytes(), &state) != nil {
			t.Fatal(w.Body)
		}
		return state
	}
	initial := settingRequest(h, c, dnsPath, "GET", "", nil)
	var s dnsconfig.State
	if initial.Code != 200 || json.Unmarshal(initial.Body.Bytes(), &s) != nil || s.Rules == nil || len(s.Subscriptions) < 3 {
		t.Fatal(initial.Body)
	}
	r := dnsrules.Rule{Name: "Ads.Example.", Action: "block", Match: "suffix", Enabled: true, Remark: "测试"}
	data, _ := json.Marshal([]dnsrules.Rule{r})
	payload := fmt.Sprintf(`{"action":"rules","revision":%q,"rules":%s}`, s.Revision, data)
	if w := settingRequest(h, nil, dnsPath, "POST", payload, archiveHeaders); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := settingRequest(h, c, dnsPath, "POST", payload, func(header http.Header) { archiveHeaders(header); header.Set("Origin", "https://other.test") }); w.Code != 403 {
		t.Fatal(w.Code)
	}
	post(400, strings.Replace(payload, `"enabled":true`, `"enabled":null`, 1))
	post(400, strings.Replace(payload, `"enabled":true`, `"enabled":false,"enabled":true`, 1))
	post(400, strings.Replace(payload, string(data), "null", 1))
	saved := post(200, payload)
	if saved.Rules[0].Name != "ads.example" || saved.Revision == s.Revision {
		t.Fatal(saved)
	}
	post(412, payload)
	got := settingRequest(h, c, dnsPath+"/lookup?name=a.ads.example", "GET", "", nil)
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"action":"block"`) {
		t.Fatal(got.Code, got.Body)
	}
	sub := dnsrules.Subscription{Name: "custom", URL: "https://example.com/filter", Format: "auto", Action: "block", UpdateHours: 24}
	data, _ = json.Marshal(sub)
	save := fmt.Sprintf(`{"action":"save","revision":%q,"subscription":%s}`, s.SubscriptionsRevision, data)
	changed := post(200, save)
	if len(changed.Subscriptions) != len(s.Subscriptions)+1 || changed.Revision != saved.Revision {
		t.Fatal(changed)
	}
	post(412, save)
	post(400, fmt.Sprintf(`{"action":"delete","revision":%q,"id":"anti-ad"}`, changed.SubscriptionsRevision))
	id := changed.Subscriptions[0].ID
	presets := []string{}
	for _, row := range s.Subscriptions {
		presets = append(presets, row.ID)
	}
	slices.Reverse(presets)
	ids, _ := json.Marshal(presets)
	// 无关的自定义订阅变更保留预置组的排序版本.
	reorder := fmt.Sprintf(`{"action":"reorder","revision":%q,"preset":true,"ids":%s}`, s.PresetRevision, ids)
	post(400, strings.Replace(reorder, `"preset":true,`, "", 1))
	post(400, strings.Replace(reorder, `"preset":true`, `"preset":null`, 1))
	post(400, strings.Replace(reorder, `"preset":true`, `"preset":true,"id":"a"`, 1))
	post(400, strings.Replace(reorder, `"reorder"`, `"update"`, 1))
	post(400, strings.Replace(reorder, presets[0], id, 1))
	post(400, strings.Replace(reorder, presets[0], presets[1], 1))
	post(400, strings.Replace(reorder, string(ids), "[]", 1))
	reordered := post(200, reorder)
	if reordered.Subscriptions[1].ID != presets[0] || reordered.CustomRevision != changed.CustomRevision {
		t.Fatal(reordered.Subscriptions)
	}
	post(412, reorder)
	post(200, fmt.Sprintf(`{"action":"reorder","revision":%q,"preset":false,"ids":[%q]}`, changed.CustomRevision, id))
	post(200, fmt.Sprintf(`{"action":"delete","revision":%q,"id":%q}`, reordered.SubscriptionsRevision, id))
}
