package server

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

type deviceNameRecoveryRouter struct {
	*fakeRouter
	calls atomic.Int32
}

func (r *deviceNameRecoveryRouter) RecoverDeviceHostname(context.Context) error {
	switch r.calls.Add(1) {
	case 1:
		return openwrt.ErrDeviceHostnameBlocked
	case 2:
		return openwrt.ErrDeviceHostnameRecovery
	}
	return nil
}

// 启动发现冲突时等待手动核对. 手动重试遇到临时故障时由同一调度器继续执行.
func TestDeviceHostnameRecoveryQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &deviceNameRecoveryRouter{fakeRouter: &fakeRouter{}}
		h := newHandler(t, r.fakeRouter).(*api)
		h.router = r
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		h.AdoptSystemConfig(t.Context())
		time.Sleep(time.Minute)
		status := readRecovery(t, h, c)
		if len(status.Tasks) != 1 || status.Tasks[0] != (recoveryTask{ID: "device-hostname", State: "blocked"}) || r.calls.Load() != 1 {
			t.Fatal(status)
		}
		body := `{"id":"device-hostname","expected":"` + status.Revision + `"}`
		send := func(want int) {
			t.Helper()
			if w := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders); w.Code != want {
				t.Fatal(w.Code, w.Body)
			}
		}
		send(202)
		synctest.Wait()
		send(412)
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0].State != "waiting" {
			t.Fatal(tasks)
		}

		// 独立的 WiFi 任务等待服务时, 设备主机名仍能完成自动恢复.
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
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0].ID != "wifi" || r.calls.Load() != 3 {
			t.Fatal(tasks, r.calls.Load())
		}
		close(release)
		synctest.Wait()
		send(412)
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 0 {
			t.Fatal(tasks)
		}
	})
}
