package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/rulesync"
)

type davDevice struct {
	*cleanupRouter
	plans    map[string]openwrt.RuleSyncSchedule
	failures []error
	mu       sync.Mutex
	rules    []proxy.SyncRule
	outlets  proxy.SyncOutlets
}

func (d *davDevice) schedule(command string) openwrt.RuleSyncSchedule {
	s := d.plans[command]
	if s.Plan.Kind == "" {
		s.Plan = openwrt.SyncPlan{Kind: "daily", Time: "00:00"}
	}
	s.Timezone = "UTC"
	s.Revision = openwrt.Revision([]any{command, s.Plan, s.Enabled})
	return s
}

func (d *davDevice) RuleSyncSchedule(_ context.Context, hosts bool) (openwrt.RuleSyncSchedule, error) {
	if hosts {
		return d.schedule("sync-hosts"), nil
	}
	return d.schedule("sync-rules"), nil
}

func (d *davDevice) SetSyncPlan(_ context.Context, command string, enabled bool, plan openwrt.SyncPlan, expected string) error {
	if expected != d.schedule(command).Revision {
		return openwrt.ErrRuleSyncChanged
	}
	d.plans[command] = openwrt.RuleSyncSchedule{Enabled: enabled, Plan: plan}
	return nil
}

func (d *davDevice) RuleSyncEnabled(hosts bool) (bool, error) {
	s, err := d.RuleSyncSchedule(context.Background(), hosts)
	return s.Enabled, err
}

func (d *davDevice) RecoverRuleSyncSchedule(context.Context) error {
	if len(d.failures) == 0 {
		return nil
	}
	err := d.failures[0]
	d.failures = d.failures[1:]
	return err
}

func (d *davDevice) ReadRules() ([]proxy.SyncRule, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.rules), nil
}

func (d *davDevice) ApplyRules(_ context.Context, rev string, rows []proxy.SyncRule) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if rev != openwrt.Revision(d.rules) {
		return proxy.ErrChanged
	}
	d.rules = rows
	return nil
}

type davAPI struct {
	h      *api
	cookie *http.Cookie
	device *davDevice
}

func newDavAPI(t *testing.T) davAPI {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, layout.DataLink), 0700); err != nil {
		t.Fatal(err)
	}
	h, router, cookie := newCleanupAPI(t)
	d := &davDevice{cleanupRouter: router, plans: map[string]openwrt.RuleSyncSchedule{}, rules: []proxy.SyncRule{}}
	d.hosts = []openwrt.Host{}
	h.dav = rulesync.New(root, d, d)
	h.proxy = &proxyFixture{action: func(q proxy.Command, _ io.Reader, _ func(proxy.Progress)) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if q.Revision != openwrt.Revision(d.rules) {
			return proxy.ErrChanged
		}
		d.rules = append(d.rules, proxy.SyncRule{ID: openwrt.Revision(q.Value), RuleEntry: proxy.RuleEntry{Value: q.Value, Mode: q.Mode}})
		return nil
	}}
	return davAPI{h, cookie, d}
}

func (f davAPI) send(t *testing.T, path, body string, want int, result any) {
	t.Helper()
	method := "POST"
	if body == "" {
		method = "GET"
	}
	w := settingRequest(f.h, f.cookie, path, method, body, archiveHeaders)
	if w.Code != want || strings.Contains(w.Body.String(), davSecret) || strings.Contains(w.Body.String(), `"password"`) {
		t.Fatalf("%s %s: HTTP %d, want %d, response %s", method, path, w.Code, want, w.Body)
	}
	if result != nil && json.Unmarshal(w.Body.Bytes(), result) != nil {
		t.Fatalf("%s: %s", path, w.Body)
	}
}

func (f davAPI) settings(t *testing.T, body string) rulesync.Settings {
	t.Helper()
	var s rulesync.Settings
	f.send(t, webdavPath, body, 200, &s)
	if !openwrt.ValidRevision(s.Revision) {
		t.Fatal(s)
	}
	return s
}

func (f davAPI) status(t *testing.T, path, body string) rulesync.Status {
	t.Helper()
	var s rulesync.Status
	f.send(t, path, body, 200, &s)
	if !openwrt.ValidRevision(s.Revision) {
		t.Fatal(s)
	}
	return s
}

const davSecret = "private-test-key"

func davConfig(action, revision, url, user, pass string) string {
	return fmt.Sprintf(`{"action":%q,"revision":%q,"address":%q,"username":%q,"password":%q}`, action, revision, url, user, pass)
}

func davCommand(action, revision string) string {
	return fmt.Sprintf(`{"action":%q,"revision":%q,"choices":{}}`, action, revision)
}

func TestWebDAVAuthorization(t *testing.T) {
	f := newDavAPI(t)
	for _, path := range []string{webdavPath, rulesSyncPath, outletsSyncPath, hostsSyncPath} {
		for _, tc := range []struct {
			method string
			cookie *http.Cookie
			header func(http.Header)
			want   int
		}{
			{"GET", nil, nil, 401}, {"POST", nil, archiveHeaders, 401},
			{"POST", f.cookie, nil, 403}, {"PUT", f.cookie, nil, 405},
			{"POST", f.cookie, func(h http.Header) { archiveHeaders(h); h.Set("Origin", "https://other.invalid") }, 403},
			{"POST", f.cookie, func(h http.Header) { archiveHeaders(h); h.Set("Content-Type", "text/plain") }, 415},
		} {
			w := settingRequest(f.h, tc.cookie, path, tc.method, "", tc.header)
			if w.Code != tc.want {
				t.Errorf("%s %s: HTTP %d, want %d", tc.method, path, w.Code, tc.want)
			}
		}
		f.send(t, path+"?extra=1", "", 400, nil)
		f.send(t, path, `{"action":"enable","action":"disable"}`, 400, nil)
	}
	rev := f.settings(t, "").Revision
	save := davConfig("save", rev, "https://example.org/", "user", davSecret)
	for _, body := range []string{
		strings.Replace(save, `"username":"user",`, "", 1),
		strings.Replace(save, `"username":"user"`, `"username":null`, 1),
		strings.Replace(save, `"username"`, `"other"`, 1),
		strings.Replace(save, "https:", "file:", 1),
		strings.Replace(save, "save", "delete", 1),
	} {
		f.send(t, webdavPath, body, 400, nil)
	}
	for _, path := range []string{rulesSyncPath, outletsSyncPath, hostsSyncPath} {
		cmd := davCommand("enable", f.status(t, path, "").Revision)
		f.send(t, path, cmd, 400, nil)
	}
	if len(f.device.plans) != 0 || f.settings(t, "").Address != "" {
		t.Fatal("invalid input changed settings")
	}
	f.settings(t, save)
	choice := `"` + rev + `":"local"`
	for _, path := range []string{rulesSyncPath, outletsSyncPath, hostsSyncPath} {
		cmd := davCommand("resolve", f.status(t, path, "").Revision)
		for _, choices := range []string{"null", "[]", `{"bad":"local"}`, `{"` + rev + `":"both"}`, "{" + choice + "," + choice + "}"} {
			f.send(t, path, strings.Replace(cmd, "{}", choices, 1), 400, nil)
		}
	}
}

func TestWebDAVRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDavAPI(t)
		f.device.failures = []error{openwrt.ErrCronConflict, context.DeadlineExceeded}
		f.h.AdoptSystemConfig(t.Context())
		blocked := readRecovery(t, f.h, f.cookie)
		if len(blocked.Tasks) != 1 || blocked.Tasks[0] != (recoveryTask{ID: "rules-sync", State: "blocked"}) {
			t.Fatal(blocked)
		}
		f.send(t, recoveryPath, `{"id":"rules-sync","expected":"`+blocked.Revision+`"}`, 202, nil)
		synctest.Wait()
		if tasks := readRecovery(t, f.h, f.cookie).Tasks; len(tasks) != 1 || tasks[0].State != "waiting" {
			t.Fatal(tasks)
		}
		time.Sleep(initialRetry)
		synctest.Wait()
		if tasks := readRecovery(t, f.h, f.cookie).Tasks; len(tasks) != 0 || len(f.device.failures) != 0 {
			t.Fatal(tasks)
		}
	})
}
