package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
	"capybara/internal/tasks"
)

const rebootTaskBody = `{"id":"","revision":"","timezone":"UTC","name":"重启路由器","action":"reboot","plans":[{"enabled":false,"kind":"daily","cron":"0 4 * * *"}]}`

func (f *fakeTasks) RebootTask(_ context.Context, id, revision string, request func() error) error {
	if id != strings.Repeat("a", 32) || revision != strings.Repeat("1", 64) {
		return openwrt.ErrTaskChanged
	}
	f.starts++
	if f.failure != nil {
		return f.failure
	}
	return request()
}

func TestTaskRebootDefinition(t *testing.T) {
	h := newHandler(t, &fakeRouter{}).(*api)
	f := new(fakeTasks)
	h.runtime.Tasks = f
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, action := range []string{
		`"action":null`, `"action":""`, `"action":"reboot","code":""`, `"action":"other"`,
		`"action":"reboot","timeout":0`, `"action":"reboot","interpreter":"sh"`, `"action":"reboot","code":"echo hi"`,
	} {
		body := strings.Replace(rebootTaskBody, `"action":"reboot"`, action, 1)
		if w := settingRequest(h, c, tasksPath+"/save", "POST", body, archiveHeaders); w.Code != 400 {
			t.Fatal(action, w.Code)
		}
	}
	w := settingRequest(h, c, tasksPath+"/save", "POST", rebootTaskBody, archiveHeaders)
	if w.Code != 200 || f.starts != 0 || f.writes != 1 || f.change.Definition.Action != tasks.ActionReboot || f.change.Definition.Plans[0].Enabled {
		t.Fatal(w.Code, f)
	}
	// 老页面从原地址提交的请求不能再次写入独立的重启配置.
	if got := settingRequest(h, c, "/api/session/reboot-plan", "PUT", "{}", nil); got.Code != http.StatusNotFound {
		t.Fatal(got.Code)
	}
}

func TestTaskRebootConfirmation(t *testing.T) {
	isolateRebootGuard(t)
	calls := 0
	h := newHandler(t, &fakeRouter{reboot: func(context.Context) error {
		calls++
		if _, err := rebootlock.Activity(activityPath); !errors.Is(err, rebootlock.ErrBusy) {
			t.Fatal("missing reboot protection", err)
		}
		if calls == 1 {
			return errors.New("unavailable")
		}
		return nil
	}}).(*api)
	f := new(fakeTasks)
	h.runtime.Tasks = f
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	target := `{"id":"` + strings.Repeat("a", 32) + `","revision":"` + strings.Repeat("1", 64) + `"}`
	check := func(body string, want int) {
		t.Helper()
		got := settingRequest(h, c, tasksPath+"/reboot", "POST", body, archiveHeaders)
		if got.Code != want {
			t.Fatal(got.Code, want)
		}
	}
	check("{}", 400)
	check(rebootTaskBody, 400)
	check(strings.Replace(target, "1", "2", 1), 412)
	finish := h.beginActivity(nil, sharedChange)
	check(target, 423)
	finish()
	if calls != 0 || f.starts != 0 {
		t.Fatal(calls, f.starts)
	}
	check(target, 503)
	check(target, 202)
	check(target, 429)
	if w := rebootRequest(h, c, nil); w.Code != 429 || calls != 2 || f.starts != 2 {
		t.Fatal(w.Code, calls, f.starts)
	}
}
