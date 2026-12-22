package server

import (
	"context"
	"testing"
	"testing/synctest"

	"capybara/internal/openwrt"
)

func (r *fakeRouter) RefreshDeviceLimits(context.Context) error {
	r.limitMigrations++
	return r.failure
}

func TestAdoptSystemConfig(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		a := newHandler(t, r).(*api)
		defer a.WaitForSetup()
		c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		attempts := 0
		a.runtime.UpgradeRebootGuard = func(context.Context) error {
			attempts++
			if attempts == 1 {
				return openwrt.ErrCronConflict
			}
			return nil
		}
		// 手动修改的旧计划在系统恢复中等待核对, 其余配置继续处理.
		a.AdoptSystemConfig(t.Context())
		report := readRecovery(t, a, c)
		if r.limitMigrations != 1 || attempts != 1 || len(report.Tasks) != 1 ||
			report.Tasks[0].ID != "reboot" || report.Tasks[0].State != "blocked" {
			t.Fatal(report, r.limitMigrations, attempts)
		}
		body := `{"id":"reboot","expected":"` + report.Revision + `"}`
		if res := settingRequest(a, c, recoveryPath, "POST", body, archiveHeaders); res.Code != 202 {
			t.Fatal(res.Code)
		}
		synctest.Wait()
		if updated := readRecovery(t, a, c); attempts != 2 || len(updated.Tasks) != 0 {
			t.Fatal(updated, attempts)
		}
	})
}
