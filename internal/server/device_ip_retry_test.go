package server

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

type deviceIPRecoveryRouter struct {
	*fakeRouter
	calls atomic.Int32
}

func (r *deviceIPRecoveryRouter) RecoverDeviceHostname(context.Context) error {
	return openwrt.ErrDeviceHostnameBlocked
}

func (r *deviceIPRecoveryRouter) RecoverDeviceIP(context.Context) error {
	switch r.calls.Add(1) {
	case 1:
		return openwrt.ErrDeviceIPBlocked
	case 2:
		return openwrt.ErrDeviceIPRecovery
	}
	return nil
}

// 启动时各自识别主机名和固定 IP 的冲突. 手动重试固定 IP 遇到临时故障后由调度器接续.
func TestDeviceIPRecoveryQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &deviceIPRecoveryRouter{fakeRouter: &fakeRouter{}}
		h := newHandler(t, r.fakeRouter).(*api)
		h.router = r
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		h.AdoptSystemConfig(t.Context())
		time.Sleep(time.Minute)
		status := readRecovery(t, h, c)
		hostname := recoveryTask{ID: "device-hostname", State: "blocked"}
		if len(status.Tasks) != 2 || status.Tasks[0] != hostname || status.Tasks[1] != (recoveryTask{ID: "device-ip", State: "blocked"}) || r.calls.Load() != 1 {
			t.Fatal(status, r.calls.Load())
		}
		body := `{"id":"device-ip","expected":"` + status.Revision + `"}`
		send := func(want int) {
			t.Helper()
			if w := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders); w.Code != want {
				t.Fatal(w.Code, w.Body)
			}
		}
		send(202)
		synctest.Wait()
		send(412)
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 2 || tasks[0] != hostname || tasks[1] != (recoveryTask{ID: "device-ip", State: "waiting"}) {
			t.Fatal(tasks)
		}

		// 固定 IP 的恢复可与独立的 WiFi 后台操作并行, 完成后保留主机名的冲突提示.
		release := make(chan struct{})
		h.runtime.RetryWiFi = func(ctx context.Context) bool {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return false
		}
		h.scheduleWiFiRecovery()
		time.Sleep(initialRetry)
		synctest.Wait()
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 2 || tasks[0] != (recoveryTask{ID: "wifi", State: "running"}) ||
			tasks[1] != hostname || r.calls.Load() != 3 {
			t.Fatal(tasks, r.calls.Load())
		}
		close(release)
		synctest.Wait()
		send(412)
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0] != hostname {
			t.Fatal(tasks)
		}
	})
}
