package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type fakeRouter struct {
	dohFixture
	limitMigrations     int
	calls, reads        int
	version             [32]byte
	failure, accountErr error
	hostname, zone      string
	configuredHostname  *string
	hosts               []openwrt.Host
	devices             []openwrt.Device
	deviceEvents        chan openwrt.DeviceEvent
	blocked             []openwrt.DeviceBlock
	deviceNames         map[string]string
	deviceIPs           map[string]string
	radio               openwrt.WiFiRadioInput
	wifiRef             openwrt.WiFiRef
	wifiUpdate          openwrt.WiFiUpdate
	writes              int
	writeErr, zoneErr   error
	reboot              func(context.Context) error
	setupTraffic        func(context.Context) error
}

func (r *fakeRouter) Authenticate(_ context.Context, password string) ([32]byte, error) {
	r.calls++
	if password != "correct" {
		return [32]byte{}, openwrt.ErrUnauthorized
	}
	return r.AccountVersion()
}

func (r *fakeRouter) AccountVersion() ([32]byte, error) {
	return r.version, r.accountErr
}

func (r *fakeRouter) hostnameState() openwrt.HostnameState {
	name := r.hostname
	if name == "" {
		name = "test-router"
	}
	state := openwrt.HostnameState{Hostname: name, Configured: name}
	if r.configuredHostname != nil {
		state.Configured = *r.configuredHostname
	}
	return state
}

func (r *fakeRouter) Status(_ context.Context) (openwrt.System, error) {
	r.reads++
	return openwrt.System{Hostname: r.hostnameState().Hostname}, r.failure
}

func (r *fakeRouter) Hostname(context.Context) (openwrt.HostnameState, error) {
	return r.hostnameState(), r.failure
}

func (r *fakeRouter) SetHostname(_ context.Context, expected openwrt.HostnameState, name string) error {
	current := r.hostnameState()
	if current.Hostname == name && current.Configured == name {
		return nil
	}
	if current != expected {
		return openwrt.ErrHostnameChanged
	}
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.hostname = name
	r.configuredHostname = nil
	return nil
}

func (r *fakeRouter) LocalTime(context.Context) (time.Time, error) {
	local := time.Date(2026, 12, 18, 16, 5, 0, 0, time.FixedZone("CST", 8*3600))
	if r.zone == "UTC" {
		local = local.UTC()
	}
	return local, r.failure
}

func openDatabase(t *testing.T, path string) *store.Store {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newHandler(t *testing.T, r router) Handler {
	t.Helper()
	db := openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db"))
	h := New(r, fstest.MapFS{"index.html": {Data: []byte("home")}}, db).(*api)
	// 设备清理和启动恢复都会检查代理目录. 用独立的代理状态隔离宿主机的 /opt 权限和配置.
	h.proxy = &proxyFixture{}
	return h
}

const valid = `{"password":"correct"}`

func request(h http.Handler, method, body string, c *http.Cookie, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/session", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Capybara-Request", "1")
	}
	if c != nil {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestRoutes(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/", 200}, {"POST", "/", 405}, {"GET", "/api/missing", 404}, {"GET", "/api/session", 401},
		{"PUT", "/api/session", 405}, {"GET", "/api/session/fake", 404},
		{"GET", "/api/session/hostname", 401}, {"POST", "/api/session/hostname", 405},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.want || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestSessionLifecycle(t *testing.T) {
	r := new(fakeRouter)
	h := newHandler(t, r)
	res := request(h, "POST", valid, nil, "http://example.com")
	if res.Code != 200 || !strings.Contains(res.Body.String(), "test-router") || !strings.Contains(res.Body.String(), `"user":"root"`) {
		t.Fatalf("login: %d %s", res.Code, res.Body)
	}
	if strings.Contains(res.Body.String()+res.Header().Get("Set-Cookie"), "correct") {
		t.Fatal("credential leak")
	}
	c := res.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 259200 || c.Value == "" {
		t.Fatal("cookie settings")
	}
	if request(h, "GET", "", c, "").Code != 200 {
		t.Fatal("restore session")
	}
	if request(h, "DELETE", "", c, "http://other.invalid").Code != 403 {
		t.Fatal("cross-origin logout")
	}
	res = request(h, "DELETE", "", c, "http://example.com")
	if res.Code != 204 || res.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("logout")
	}
	if request(h, "GET", "", c, "").Code != 401 {
		t.Fatal("session reused after logout")
	}
}

func TestLoginValidation(t *testing.T) {
	r := new(fakeRouter)
	h := newHandler(t, r)
	for _, tc := range []struct {
		body, origin string
		want         int
	}{
		{valid, "", 403}, {valid, "http://other.invalid", 403},
		{`{"username":"root","password":"correct"}`, "http://example.com", 400},
		{`{"password":"wrong","password":"correct"}`, "http://example.com", 400},
		{`{"password":""}`, "http://example.com", 400},
		{valid + "{}", "http://example.com", 400},
		{strings.Repeat(" ", 4097) + valid, "http://example.com", 400},
	} {
		if got := request(h, "POST", tc.body, nil, tc.origin); got.Code != tc.want || r.calls != 0 {
			t.Fatalf("validation: %d, calls %d", got.Code, r.calls)
		}
	}
	for i := 0; i < 5; i++ {
		if w := request(h, "POST", `{"password":"wrong"}`, nil, "http://example.com"); w.Code != 401 || len(w.Result().Cookies()) != 0 {
			t.Fatal("invalid password")
		}
	}
	if request(h, "POST", valid, nil, "http://example.com").Code != 429 || r.calls != 5 {
		t.Fatal("login limit")
	}
}

func TestStatusFailure(t *testing.T) {
	r := new(fakeRouter)
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.accountErr = openwrt.ErrUnauthorized
	if request(h, "GET", "", c, "").Code != 401 {
		t.Fatal("expired")
	}
	r.accountErr = nil
	if request(h, "GET", "", c, "").Code != 401 {
		t.Fatal("stale session restored")
	}
	r.failure = errors.New("rpc offline")
	if res := request(h, "POST", valid, nil, "http://example.com"); res.Code != 503 || len(res.Result().Cookies()) != 0 {
		t.Fatal("cookie issued on partial login")
	}
}

func TestAttemptWindow(t *testing.T) {
	s := state{attempts: make(map[string][]time.Time)}
	now := time.Now()
	for i := 0; i < 5; i++ {
		s.allow("ip", now)
	}
	if s.allow("ip", now) || !s.allow("other", now) || !s.allow("ip", now.Add(time.Minute)) {
		t.Fatal("bad limit window")
	}
}
