package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"capybara/internal/update"
)

const (
	updatePath   = sessionPath + "/update"
	checkBody    = `{"action":"check"}`
	downloadBody = `{"action":"download","version":"1.10.1"}`
	restartBody  = `{"action":"restart","version":"1.10.1"}`
)

type fakeUpdater struct {
	disabled                          bool
	release                           update.Release
	checkErr, downloadErr, restartErr error
	start, finish                     chan struct{}
	checks, downloads, restarts       int
}

func (u *fakeUpdater) Supported() bool { return !u.disabled }
func (u *fakeUpdater) Latest(context.Context) (update.Release, error) {
	u.checks++
	if u.release.Version != "" {
		return u.release, u.checkErr
	}
	return update.Release{Version: "1.10.1", Size: 12, UpgradeFrom: "1.9.4,1.0.0"}, u.checkErr
}
func (u *fakeUpdater) Download(ctx context.Context, r update.Release, emit func(int64)) error {
	u.downloads++
	emit(6)
	if u.start != nil {
		close(u.start)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-u.finish:
		}
	}
	if u.downloadErr != nil {
		return u.downloadErr
	}
	emit(r.Size)
	return nil
}
func (u *fakeUpdater) Restart(ctx context.Context, r update.Release) error {
	u.restarts++
	return u.restartErr
}

func updateRequest(h http.Handler, cookie *http.Cookie, body string, edit func(http.Header)) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	return settingRequest(h, cookie, updatePath, method, body, func(header http.Header) {
		header.Set("Origin", "http://example.com")
		header.Set("X-Capybara-Request", "1")
		header.Set("Content-Type", "application/json")
		if edit != nil {
			edit(header)
		}
	})
}

func testUpdate(t *testing.T, u *fakeUpdater, version string) (*api, func(string, int) updateStatus) {
	t.Helper()
	h := newHandler(t, &fakeRouter{}).(*api)
	h.proxy = &proxyFixture{}
	h.runtime.Updater = u
	h.runtime.Version = version
	h.updates.init(h.runtime)
	t.Cleanup(h.WaitForSetup)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	return h, func(body string, code int) updateStatus {
		t.Helper()
		w := updateRequest(h, c, body, nil)
		if w.Code != code {
			t.Fatalf("%s: got %d want %d", body, w.Code, code)
		}
		var status updateStatus
		if code < 400 && json.Unmarshal(w.Body.Bytes(), &status) != nil {
			t.Fatalf("invalid response: %s", w.Body)
		}
		return status
	}
}

func waitUpdate(t *testing.T, h *api) {
	t.Helper()
	h.updates.mu.Lock()
	done := h.updates.done
	h.updates.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("update hung")
		}
	}
}

func TestUpdateAuthorization(t *testing.T) {
	u := &fakeUpdater{}
	h, call := testUpdate(t, u, "1.9.4")
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, body := range []string{"", checkBody, downloadBody, restartBody} {
		if updateRequest(h, nil, body, nil).Code != 401 ||
			updateRequest(h, c, body, func(h http.Header) { h.Set("Origin", "https://other.invalid") }).Code != 403 {
			t.Fatalf("authorization: %s", body)
		}
		if body != "" && updateRequest(h, c, body, func(h http.Header) { h.Del("X-Capybara-Request") }).Code != 403 {
			t.Fatal("missing write header")
		}
	}
	for _, body := range []string{`{}`, `{"action":"check","url":"https://example.com"}`,
		`{"action":"check","version":null}`, `{"action":"check","version":"2.0.0"}`,
		`{"action":"restart"}`, `{"action":"download","version":""}`,
		`{"action":"install"}`, `{"action":"check","action":"check"}`} {
		call(body, 400)
	}
	call(downloadBody, 409)
	call(restartBody, 409)
	if got := call("", 200); got.State != "idle" || got.Current != "1.9.4" || !got.Supported || u.checks+u.downloads+u.restarts != 0 {
		t.Fatalf("unexpected work: %+v", got)
	}
}

func TestUpdateDevelopmentBuild(t *testing.T) {
	// 模拟安装路径和平台均支持更新的开发板, 包括旧页面直接提交的下载和重启请求.
	u := &fakeUpdater{}
	_, call := testUpdate(t, u, "")
	for _, body := range []string{checkBody, downloadBody, restartBody} {
		call(body, http.StatusUnprocessableEntity)
	}
	if got := call("", 200); got != (updateStatus{State: "idle"}) {
		t.Fatalf("development update status: %+v", got)
	}
	if u.checks+u.downloads+u.restarts != 0 {
		t.Fatalf("updater invoked: %+v", u)
	}
}

func TestUpdateIncompatible(t *testing.T) {
	u := &fakeUpdater{release: update.Release{Version: "1.10.1", Size: 12, UpgradeFrom: "1.9.4"}}
	h, call := testUpdate(t, u, "1.0.0")
	check := func() updateStatus {
		t.Helper()
		call(checkBody, 202)
		waitUpdate(t, h)
		return call("", 200)
	}
	if got := check(); got.State != "failed" || got.Reason != "incompatible" || got.Latest != "1.10.1" ||
		got.Current != "1.0.0" || got.Size != 0 || len(got.RequestID) != 16 {
		t.Fatalf("incompatible release: %+v", got)
	}
	call(downloadBody, 409)
	call(restartBody, 409)
	// 旧页面的操作即使碰到残留的可下载或已就绪状态也要重新核对名单.
	h.updates.release = u.release
	h.updates.status.State = "available"
	call(downloadBody, 409)
	h.updates.status.State = "ready"
	call(restartBody, 409)
	u.release.UpgradeFrom = ""
	if got := check(); got.State != "failed" || got.Reason != "release" || got.Latest != "" {
		t.Fatalf("missing compatibility information: %+v", got)
	}
	if u.downloads != 0 || u.restarts != 0 {
		t.Fatal("incompatible release started")
	}
	u.release.UpgradeFrom = "1.9.4,1.0.0"
	if got := check(); got.State != "available" || got.Reason != "" || got.RequestID != "" {
		t.Fatalf("retry: %+v", got)
	}
	call(downloadBody, 202)
	waitUpdate(t, h)
	if u.downloads != 1 {
		t.Fatal("failed to download a compatible release")
	}
}

func TestUpdateLifecycle(t *testing.T) {
	u := &fakeUpdater{start: make(chan struct{}), finish: make(chan struct{})}
	h, call := testUpdate(t, u, "1.9.4")
	if got := call(checkBody, 202); got.State != "checking" {
		t.Fatal(got)
	}
	waitUpdate(t, h)
	if got := call("", 200); got.State != "available" || got.Latest != "1.10.1" || got.Size != 12 {
		t.Fatal(got)
	}
	call(restartBody, 409)
	call(`{"action":"download","version":"0.1.1"}`, 409)
	call(downloadBody, 202)
	select {
	case <-u.start:
	case <-time.After(2 * time.Second):
		t.Fatal("download never started")
	}
	if got := call("", 200); got.State != "downloading" || got.Downloaded != 6 {
		t.Fatal(got)
	}
	for _, body := range []string{checkBody, downloadBody, restartBody} {
		call(body, 503)
	}
	close(u.finish)
	waitUpdate(t, h)
	if got := call("", 200); got.State != "ready" || got.Downloaded != 12 || u.restarts != 0 {
		t.Fatal(got)
	}
	call(`{"action":"restart","version":"1.2.3"}`, 409)
	h.activity.RLock()
	call(restartBody, 503)
	h.activity.RUnlock()
	call(restartBody, 202)
	waitUpdate(t, h)
	if got := call("", 200); got.State != "restarting" || u.checks != 1 || u.downloads != 1 || u.restarts != 1 {
		t.Fatal(got)
	}
	call(restartBody, 503)
}

func TestUpdateRecovery(t *testing.T) {
	u := &fakeUpdater{checkErr: update.ErrRateLimit, downloadErr: update.ErrVerification, restartErr: errors.New("failure")}
	h, call := testUpdate(t, u, "1.9.4")
	run := func(body, state, reason string) {
		t.Helper()
		call(body, 202)
		waitUpdate(t, h)
		got := call("", 200)
		if got.State != state || got.Reason != reason || (reason != "") != (len(got.RequestID) == 16) {
			t.Fatalf("%s: %+v", body, got)
		}
	}
	run(checkBody, "failed", "rate_limit")
	u.checkErr = errors.Join(update.ErrStorage, update.ErrCleanupConflict)
	run(checkBody, "failed", "conflict")
	u.checkErr = nil
	run(checkBody, "available", "")
	run(downloadBody, "failed", "verification")
	call(restartBody, 409)
	u.downloadErr = nil
	run(checkBody, "available", "")
	run(downloadBody, "ready", "")
	run(restartBody, "failed", "install")
	if !h.activity.TryLock() {
		t.Fatal("restart failure blocked settings")
	}
	h.activity.Unlock()
	run(checkBody, "available", "")
}

func TestUpdatePlatformAndVersion(t *testing.T) {
	for _, tc := range []struct {
		version  string
		disabled bool
		state    string
		code     int
	}{
		{"1.10.1", false, "latest", 409}, {"2.5.2", false, "latest", 409}, {"1.9.4", true, "available", 422},
	} {
		u := &fakeUpdater{disabled: tc.disabled}
		h, call := testUpdate(t, u, tc.version)
		call(checkBody, 202)
		waitUpdate(t, h)
		if got := call("", 200); got.State != tc.state {
			t.Fatal(got)
		}
		call(downloadBody, tc.code)
		if u.downloads != 0 {
			t.Fatal("downloaded incompatible version")
		}
	}
}

func TestUpdateStop(t *testing.T) {
	u := &fakeUpdater{start: make(chan struct{})}
	h, call := testUpdate(t, u, "1.9.4")
	call(checkBody, 202)
	waitUpdate(t, h)
	call(downloadBody, 202)
	h.WaitForSetup()
	call(checkBody, 503)
	if u.restarts != 0 {
		t.Fatal("restarted during shutdown")
	}
}
