package server

import (
	"context"
	"net/http"
	"testing"
)

func TestRebootPendingAcrossSessions(t *testing.T) {
	isolateRebootGuard(t)
	calls := 0
	r := &fakeRouter{
		reboot: func(context.Context) error { calls++; return nil },
		setupTraffic: func(context.Context) error {
			t.Error("started service setup during shutdown")
			return nil
		},
	}
	h := newHandler(t, r).(*api)
	h.runtime.Tasks = &fakeTasks{}
	t.Cleanup(h.WaitForSetup)
	login := func(h http.Handler) *http.Cookie {
		return request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	}
	first, second := login(h), login(h)
	if got := rebootRequest(h, first, nil); got.Code != 202 {
		t.Fatalf("reboot: HTTP %d", got.Code)
	}
	// 请求已返回, 另一浏览器仍可读取状态和计划, 写操作立即返回系统忙.
	if got := request(h, "GET", "", second, ""); got.Code != 200 {
		t.Fatalf("status: HTTP %d", got.Code)
	}
	if got := settingRequest(h, second, tasksPath, "GET", "", nil); got.Code != 200 {
		t.Fatalf("tasks: HTTP %d", got.Code)
	}
	if got := putHostname(h, second, newName, nil); got.Code != 503 || got.Header().Get("X-Capybara-Reboot-Pending") != "1" || r.writes != 0 {
		t.Fatalf("update: HTTP %d, writes=%d", got.Code, r.writes)
	}
	if got := setupRequest(h, second, "POST", setupBody, nil); got.Code != 503 || got.Header().Get("X-Capybara-Reboot-Pending") != "1" {
		t.Fatalf("service setup: HTTP %d", got.Code)
	}
	if got := rebootRequest(h, second, nil); got.Code != 429 {
		t.Fatalf("duplicate reboot: HTTP %d", got.Code)
	}

	// 新实例只有文件中的重启标记, 与原实例共享同一段保护时间.
	other := newHandler(t, r)
	c := login(other)
	assertBusy(t, other, c)
	if got := putHostname(other, c, newName, nil); got.Code != 503 || r.writes != 0 || calls != 1 {
		t.Fatalf("second instance: HTTP %d, writes=%d, reboots=%d", got.Code, r.writes, calls)
	}
}

func TestRebootPendingBlocksUpdate(t *testing.T) {
	for _, tc := range []struct{ action, state string }{{checkBody, "idle"}, {downloadBody, "available"}, {restartBody, "ready"}} {
		t.Run(tc.state, func(t *testing.T) {
			isolateRebootGuard(t)
			u := &fakeUpdater{}
			h, call := testUpdate(t, u, "1.0.0")
			if tc.action != checkBody {
				call(checkBody, 202)
				waitUpdate(t, h)
			}
			if tc.action == restartBody {
				call(downloadBody, 202)
				waitUpdate(t, h)
			}
			downloads := u.downloads
			// 在合法的下一步操作前触发重启, 确认升级进度停留在原状态.
			other := newHandler(t, &fakeRouter{reboot: func(context.Context) error { return nil }})
			c := request(other, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
			if got := rebootRequest(other, c, nil); got.Code != 202 {
				t.Fatalf("reboot: HTTP %d", got.Code)
			}
			call(tc.action, 503)
			if got := call("", 200); got.State != tc.state || u.downloads != downloads || u.restarts != 0 {
				t.Fatalf("update during shutdown: %+v", got)
			}
		})
	}
}
