package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"capybara/internal/traffic"
)

func TestCalendarSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := new(fakeRouter)
		h := newHandler(t, r).(*api)
		starts := 0
		h.runtime.SampleTraffic = func(ctx context.Context) {
			starts++
			if err := traffic.CaptureDevices(ctx, r, h.db); err != nil {
				t.Fatal(err)
			}
		}
		h.scheduleTraffic(t.Context())
		unauthorized := request(h, "GET", "", nil, "")
		if unauthorized.Code != 401 || unauthorized.Body.Len() != 0 {
			t.Fatal(unauthorized.Code)
		}
		login := request(h, "POST", valid, nil, "http://example.com")
		c := login.Result().Cookies()[0]
		for _, res := range []*httptest.ResponseRecorder{login, request(h, "GET", "", c, "")} {
			var body struct {
				WAN traffic.Report `json:"wanTraffic"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body.WAN.Start.Hour() != 0 || body.WAN.States[0] != "loading" || body.WAN.Daily[0].Date != "2026-12-18" {
				t.Fatal(err, res.Body.String())
			}
		}
		device := readDeviceTraffic(t, h, c)
		if starts != 1 || device.Start.Hour() != 0 || device.ResetAt == nil || device.ResetAt.Hour() != 16 || device.Totals[0].Download != 0 {
			t.Fatal(starts, device)
		}
		h.WaitForSetup()
	})
}
