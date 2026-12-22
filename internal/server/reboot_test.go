package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func (r *fakeRouter) Reboot(ctx context.Context) error {
	return r.reboot(ctx)
}

func rebootRequest(h http.Handler, cookie *http.Cookie, edit func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/session/reboot", nil)
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("X-Capybara-Request", "1")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if edit != nil {
		edit(req)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	return res
}

func TestManualRebootAuthorization(t *testing.T) {
	r := &fakeRouter{reboot: func(context.Context) error {
		t.Fatal("unexpected reboot")
		return nil
	}}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		got := settingRequest(h, c, "/api/session/reboot", method, "", nil)
		if got.Code != 405 || got.Header().Get("Allow") != "POST" {
			t.Fatalf("%s: %d", method, got.Code)
		}
	}
	for _, tc := range []struct {
		cookie *http.Cookie
		edit   func(*http.Request)
		want   int
	}{
		{nil, nil, 401},
		{&http.Cookie{Name: c.Name, Value: "invalid"}, nil, 401},
		{c, func(r *http.Request) { r.Header.Del("X-Capybara-Request") }, 403},
		{c, func(r *http.Request) { r.Header.Set("Origin", "http://other.invalid") }, 403},
		{c, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{c, func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader("{}"))
			r.ContentLength = 2
		}, 400},
		{c, func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(" "))
			r.ContentLength = -1
			r.TransferEncoding = []string{"chunked"}
		}, 400},
	} {
		if got := rebootRequest(h, tc.cookie, tc.edit); got.Code != tc.want {
			t.Fatalf("got %d, want %d", got.Code, tc.want)
		}
	}
	r.version[0]++
	if got := rebootRequest(h, c, nil); got.Code != 401 {
		t.Fatal("stale session accepted")
	}
}

func TestManualRebootRetry(t *testing.T) {
	isolateRebootGuard(t)
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		h := newHandler(t, &fakeRouter{reboot: func(context.Context) error {
			calls++
			if calls == 1 {
				return errors.New("unavailable")
			}
			return nil
		}})
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		manager := &fakeTasks{}
		h.(*api).runtime.Tasks = manager
		check := func(code int, retry string) {
			t.Helper()
			got := rebootRequest(h, c, nil)
			if got.Code != code || got.Header().Get("Retry-After") != retry ||
				got.Body.Len() != 0 || !hasRenewedSession(got, c) {
				t.Fatalf("got %d %s, retry %q", got.Code, got.Body, got.Header().Get("Retry-After"))
			}
		}
		check(503, "")
		if got := putHostname(h, c, newName, nil); got.Code != 200 {
			t.Fatalf("write after failed reboot: HTTP %d", got.Code)
		}
		check(202, "")
		check(429, "30")
		time.Sleep(29 * time.Second)
		check(429, "1")
		time.Sleep(time.Second)
		// synctest 只推进服务内的时钟, 在这里同步模拟跨进程保护到期.
		if err := os.Truncate(activityPath, 0); err != nil {
			t.Fatal(err)
		}
		check(202, "")
		if calls != 3 || manager.writes != 0 || manager.starts != 0 {
			t.Fatalf("expected 3 attempts and unchanged plan, got %d attempts", calls)
		}
	})
}

func TestManualRebootConcurrent(t *testing.T) {
	isolateRebootGuard(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	h := newHandler(t, &fakeRouter{reboot: func(context.Context) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return nil
	}})
	login := func() *http.Cookie {
		return request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	}
	first, second := login(), login()
	done := make(chan int, 1)
	go func() { done <- rebootRequest(h, first, nil).Code }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("reboot command did not start")
	}
	duplicate := rebootRequest(h, second, nil)
	close(release)
	if code := <-done; code != 202 || duplicate.Code != 429 || calls.Load() != 1 {
		t.Fatalf("responses: %d, %d, calls: %d", code, duplicate.Code, calls.Load())
	}
}
