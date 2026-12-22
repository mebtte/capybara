package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/doh"
	"capybara/internal/openwrt"
)

func TestDoHSetupSharedAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, first := newCleanupAPI(t)
		second := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		var logs bytes.Buffer
		h.logs = diagnostics.New(&logs, &logs)
		release := make(chan struct{})
		calls := 0
		f.apply = func(ctx context.Context, cmd doh.Command) error {
			calls++
			if !cmd.Config.Fallback || cmd.Action != "install" || cmd.Revision != dohRevision {
				t.Error(cmd)
			}
			if calls == 1 {
				select {
				case <-release:
					return fmt.Errorf("private output: %s: %w", cmd.Config.Providers[0].URL, doh.ErrInstall)
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
		post := func() {
			t.Helper()
			checkSetup(t, settingRequest(h, first, dohSetupPath, "POST", dohInstall, archiveHeaders), 202, "running", "")
		}
		post()
		synctest.Wait()
		assertBusy(t, h, second)
		if h.packages.TryLock() {
			h.packages.Unlock()
			t.Error("安装期间应独占软件包操作")
		}
		checkSetup(t, settingRequest(h, second, dohSetupPath, "POST", dohInstall, archiveHeaders), 202, "running", "")
		other := strings.Replace(dohInstall, "install", "repair", 1)
		if w := settingRequest(h, second, dohSetupPath, "POST", other, archiveHeaders); w.Code != 503 {
			t.Error(w.Code)
		}
		checkSetup(t, settingRequest(h, second, dohSetupPath, "GET", "", nil), 200, "running", "")
		close(release)
		synctest.Wait()
		checkSetup(t, settingRequest(h, first, dohSetupPath, "GET", "", nil), 200, "failed", "install")
		if w := settingRequest(h, second, hostsPath, "GET", "", nil); w.Code != 200 {
			t.Fatal("安装失败后应可独立读取域名映射", w.Code)
		}
		if calls != 1 || strings.Contains(logs.String(), "private") || !strings.Contains(logs.String(), `"action":"dns.setup"`) {
			t.Fatal(calls, logs.String())
		}
		post()
		synctest.Wait()
		checkSetup(t, settingRequest(h, first, dohSetupPath, "GET", "", nil), 200, "success", "")
		if calls != 2 {
			t.Fatal(calls)
		}
	})
}

func TestDoHSetupChangedAndTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, c := newCleanupAPI(t)
		current := openwrt.Revision("new")
		applied := 0
		f.apply = func(ctx context.Context, cmd doh.Command) error {
			if cmd.Revision != current {
				return doh.ErrChanged
			}
			if cmd.Config.Fallback {
				<-ctx.Done()
				return doh.ErrStart
			}
			applied++
			return nil
		}
		send := func(body string) {
			t.Helper()
			checkSetup(t, settingRequest(h, c, dohSetupPath, "POST", body, archiveHeaders), 202, "running", "")
			synctest.Wait()
		}
		poll := func(state, reason string) {
			t.Helper()
			checkSetup(t, settingRequest(h, c, dohSetupPath, "GET", "", nil), 200, state, reason)
		}
		body := strings.Replace(dohInstall, "install", "apply", 1)
		h.packages.Lock()
		defer h.packages.Unlock()
		send(body)
		poll("changed", "")
		body = strings.Replace(body, dohRevision, current, 1)
		send(body)
		poll("running", "")
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		poll("failed", "timeout")
		send(strings.Replace(body, `"fallback":true`, `"fallback":false`, 1))
		poll("success", "")
		if applied != 1 {
			t.Fatal(applied)
		}
	})
}

func TestDoHInterruptedRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, c := newCleanupAPI(t)
		calls := 0
		f.recoverDNS = func(context.Context) error {
			calls++
			switch calls {
			case 1:
				return doh.ErrConflict
			case 2:
				return context.DeadlineExceeded
			}
			return nil
		}
		h.AdoptSystemConfig(t.Context())
		blocked := readRecovery(t, h, c)
		if len(blocked.Tasks) != 1 || blocked.Tasks[0] != (recoveryTask{ID: "doh", State: "blocked"}) {
			t.Fatal(blocked)
		}
		time.Sleep(time.Minute)
		if calls != 1 {
			t.Fatal("人工冲突应等待用户确认")
		}
		body := `{"id":"doh","expected":"` + blocked.Revision + `"}`
		if w := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders); w.Code != 202 {
			t.Fatal(w.Code)
		}
		synctest.Wait()
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0].State != "waiting" {
			t.Fatal(tasks)
		}
		if w := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders); w.Code != 412 {
			t.Fatal(w.Code)
		}
		time.Sleep(initialRetry)
		synctest.Wait()
		if calls != 3 || len(readRecovery(t, h, c).Tasks) != 0 {
			t.Fatal(calls)
		}
		f.apply = func(context.Context, doh.Command) error { return errors.Join(doh.ErrChanged, doh.ErrRecovery) }
		checkSetup(t, settingRequest(h, c, dohSetupPath, "POST", dohInstall, archiveHeaders), 202, "running", "")
		synctest.Wait()
		checkSetup(t, settingRequest(h, c, dohSetupPath, "GET", "", nil), 200, "failed", "recovery")
		time.Sleep(initialRetry)
		synctest.Wait()
		if calls != 4 || len(readRecovery(t, h, c).Tasks) != 0 {
			t.Fatal(calls)
		}
	})
}
