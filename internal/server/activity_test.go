package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
)

// 服务测试使用独立的临时文件, 仍由内核协调不同会话和进程.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "capybara-server-")
	if err != nil {
		panic(err)
	}
	activityPath = filepath.Join(dir, "guard")
	defer os.Remove(dir)
	defer os.Remove(activityPath)
	m.Run()
}

// 成功发出重启请求后, 标记会留到下次开机. 每个这类测试独立模拟一次开机.
func isolateRebootGuard(t *testing.T) {
	t.Helper()
	previous := activityPath
	activityPath = filepath.Join(t.TempDir(), "guard")
	t.Cleanup(func() { activityPath = previous })
}

func assertBusy(t *testing.T, h http.Handler, c *http.Cookie) {
	t.Helper()
	if got := rebootRequest(h, c, nil); got.Code != http.StatusLocked || got.Header().Get("Retry-After") != "" {
		t.Fatalf("expected busy, got %d", got.Code)
	}
	if lock, err := rebootlock.Reboot(activityPath); !errors.Is(err, rebootlock.ErrBusy) {
		if lock != nil {
			lock.Close()
		}
		t.Fatal("scheduled reboot was not blocked", err)
	}
	if got := settingRequest(h, c, zonePath, "GET", "", nil); got.Code != http.StatusOK {
		t.Fatal("read-only query blocked", got.Code)
	}
}

func TestInstallationBlocksReboot(t *testing.T) {
	isolateRebootGuard(t)
	release := make(chan struct{})
	calls := 0
	h := newHandler(t, &fakeRouter{
		setupTraffic: func(context.Context) error { <-release; return nil },
		reboot:       func(context.Context) error { calls++; return nil },
	}).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var output bytes.Buffer
	h.logs = diagnostics.New(&output, &output)
	func() {
		defer h.WaitForSetup()
		defer close(release)
		checkSetup(t, setupRequest(h, c, "POST", setupBody, nil), 202, "running", "")
		assertBusy(t, h, c)
		if calls != 0 || !strings.Contains(output.String(), `"reason":"busy"`) {
			t.Fatal("expected logged busy rejection", output.String())
		}
	}()
	if calls != 0 {
		t.Fatal("queued a reboot")
	}
	if got := rebootRequest(h, c, nil); got.Code != http.StatusAccepted || calls != 1 {
		t.Fatal("expected explicit retry to work", got.Code)
	}
}

type radioWithRebootCheck struct {
	*wifiRouter
	check func()
}

func (r *radioWithRebootCheck) SetWiFiRadio(ctx context.Context, in openwrt.WiFiRadioInput) error {
	r.check()
	return r.wifiRouter.SetWiFiRadio(ctx, in)
}

func TestWiFiWriteBlocksReboot(t *testing.T) {
	r := &radioWithRebootCheck{wifiRouter: &wifiRouter{fakeRouter: &fakeRouter{}}}
	r.config.Radios = []openwrt.WiFiRadio{}
	r.config.Networks = []openwrt.WiFiNetwork{}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.check = func() { assertBusy(t, h, c) }
	if got := settingRequest(h, c, radioPath, "PUT", radioBody, nil); got.Code != 200 || r.writes != 1 {
		t.Fatal("wifi write failed", got.Code)
	}
}

func TestActivitiesAndExternalLock(t *testing.T) {
	calls := 0
	h := newHandler(t, &fakeRouter{reboot: func(context.Context) error { calls++; return nil }}).(*api)
	h.runtime.ChangePort = func(context.Context, int, func(context.Context) error) error {
		t.Fatal("changed port during reboot")
		return nil
	}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	// 模拟由其他进程持有共享锁或重启锁, 此时服务内的活动锁仍然空闲.
	lock, err := rebootlock.Activity(activityPath)
	if err != nil {
		t.Fatal(err)
	}
	assertBusy(t, h, c)
	lock.Close()
	h.runtime.Tasks = &fakeTasks{}
	scheduled, err := rebootlock.Reboot(activityPath)
	if err != nil {
		t.Fatal(err)
	}
	defer scheduled.Close()
	if got := settingRequest(h, c, tasksPath+"/save", "POST", rebootTaskBody, archiveHeaders); got.Code != 503 {
		t.Fatal(got.Code)
	}
	if got := settingRequest(h, c, settingsPath, "PUT", `{"port":9090,"expectedPort":8080}`, nil); got.Code != 503 {
		t.Fatal(got.Code)
	}
	if got := setupRequest(h, c, "POST", setupBody, nil); got.Code != 503 {
		t.Fatal(got.Code)
	}
	assertBusy(t, h, c)
	if got := rebootRequest(h, nil, nil); got.Code != 401 || calls != 0 {
		t.Fatal("unauthorized or unexpected reboot", got.Code)
	}
}

func TestUpdateBlocksReboot(t *testing.T) {
	u := &fakeUpdater{start: make(chan struct{}), finish: make(chan struct{})}
	h, call := testUpdate(t, u, "1.0.0")
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	call(checkBody, 202)
	waitUpdate(t, h)
	call(downloadBody, 202)
	<-u.start
	assertBusy(t, h, c)
	close(u.finish)
	waitUpdate(t, h)
	call(restartBody, 202)
	waitUpdate(t, h)
	assertBusy(t, h, c)
	h.WaitForSetup()
	lock, err := rebootlock.Reboot(activityPath)
	if err != nil {
		t.Fatal("shutdown retained lock", err)
	}
	lock.Close()
}
