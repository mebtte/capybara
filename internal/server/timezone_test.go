package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

const zonePath = "/api/session/timezone"
const utcRevision = "11111111111111111111111111111111"
const shanghaiRevision = "22222222222222222222222222222222"
const zoneBody = `{"zone":"Asia/Shanghai","revision":"` + utcRevision + `"}`

func (r *fakeRouter) zoneRevision() string {
	if r.zone == "Asia/Shanghai" {
		return shanghaiRevision
	}
	return utcRevision
}

func (r *fakeRouter) Timezones(context.Context) (openwrt.Timezones, error) {
	return openwrt.Timezones{Current: r.zone, Revision: r.zoneRevision(), Zones: []string{"UTC", "Asia/Shanghai"}}, r.zoneErr
}

func (r *fakeRouter) RecoverTimezone(context.Context) error { return nil }

func (r *fakeRouter) SetTimezone(_ context.Context, revision, zone string) error {
	if zone != "UTC" && zone != "Asia/Shanghai" {
		return openwrt.ErrInvalidTimezone
	}
	if zone == r.zone {
		return nil
	}
	if revision != r.zoneRevision() {
		return openwrt.ErrTimezoneChanged
	}
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.zone = zone
	return nil
}

func TestTimezoneLifecycle(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body, want string) {
		t.Helper()
		got := settingRequest(h, c, zonePath, method, body, nil)
		if got.Code != 200 || got.Header().Get("Content-Type") != "application/json" ||
			!hasRenewedSession(got, c) || strings.TrimSpace(got.Body.String()) != want {
			t.Fatalf("%s: %d %s", method, got.Code, got.Body)
		}
	}
	check("GET", "", `{"current":"UTC","revision":"`+utcRevision+`","zones":["UTC","Asia/Shanghai"],"routerTime":"2026-12-18T08:05:00Z"}`)
	saved := `{"current":"Asia/Shanghai","revision":"` + shanghaiRevision + `","zones":["UTC","Asia/Shanghai"],"routerTime":"2026-12-18T16:05:00+08:00"}`
	check("PUT", zoneBody, saved)
	check("PUT", zoneBody, saved)
	check("GET", "", saved)
	stale := `{"zone":"UTC","revision":"` + utcRevision + `"}`
	if w := settingRequest(h, c, zonePath, "PUT", stale, nil); w.Code != 412 || w.Body.Len() != 0 {
		t.Fatalf("stale edit: HTTP %d %s", w.Code, w.Body)
	}
	if r.writes != 1 || r.zone != "Asia/Shanghai" {
		t.Fatal("unexpected time zone change")
	}
}

func TestTimezoneAuthorization(t *testing.T) {
	checkSettingAuthorization(t, zonePath, zoneBody)
}

func TestTimezoneValidationAndFailures(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, body := range []string{
		"null", "{}", `{"zone":"UTC"}`, `{"zone":"UTC","revision":null}`, `{"zone":"UTC","revision":""}`,
		strings.Replace(zoneBody, utcRevision, strings.Repeat("A", 32), 1),
		strings.Replace(zoneBody, utcRevision, "bad", 1),
		strings.Replace(zoneBody, `"revision"`, `"revision":"`+utcRevision+`","revision"`, 1),
		strings.Replace(zoneBody, `"zone"`, `"zone":"UTC","zone"`, 1),
		strings.Replace(zoneBody, `"zone"`, `"Zone"`, 1),
		strings.Replace(zoneBody, `"zone"`, `"extra":true,"zone"`, 1),
		strings.Replace(zoneBody, `"Asia/Shanghai"`, "null", 1),
		strings.Replace(zoneBody, `"Asia/Shanghai"`, "42", 1),
		strings.Replace(zoneBody, "Asia/Shanghai", "", 1),
		strings.Replace(zoneBody, "Asia/Shanghai", "Unknown", 1),
		zoneBody + "{}", zoneBody + strings.Repeat(" ", 512),
	} {
		got := settingRequest(h, c, zonePath, "PUT", body, nil)
		if got.Code != 400 || r.writes != 0 {
			t.Fatalf("%q: %d writes=%d", body, got.Code, r.writes)
		}
	}
	for _, tc := range []struct {
		method string
		cause  *error
	}{
		{"PUT", &r.writeErr}, {"GET", &r.zoneErr}, {"GET", &r.failure},
	} {
		*tc.cause = errors.New("device unavailable")
		got := settingRequest(h, c, zonePath, tc.method, zoneBody, nil)
		*tc.cause = nil
		if got.Code != 503 || got.Body.Len() != 0 || r.zone != "UTC" {
			t.Fatalf("%s: %d %s", tc.method, got.Code, got.Body)
		}
	}
}
