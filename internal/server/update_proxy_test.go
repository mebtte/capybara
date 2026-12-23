package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/update"
)

const (
	programSubscription = "s0123456789abcdef"
	programGroup        = "g0123456789abcdef"
	checkProxyBody      = `{"action":"check","target":"` + programSubscription + `"}`
	downloadProxyBody   = `{"action":"download","version":"1.10.1","target":"` + programGroup + `"}`
)

func TestProgramUpdateTarget(t *testing.T) {
	h, _, c := newCleanupAPI(t)
	rev := openwrt.Revision("proxy")
	var targets []string
	h.proxy = &proxyFixture{action: func(q proxy.Command, body io.Reader, progress func(proxy.Progress)) error {
		if q.Action != "program-update-target" || body != nil || progress != nil {
			t.Error(q)
		}
		if q.Revision != rev {
			return proxy.ErrChanged
		}
		targets = append(targets, q.Target)
		return nil
	}}
	prefix := `{"action":"program-update-target","revision":"` + rev + `"`
	save := prefix + `,"target":"` + programSubscription + `"}`
	for _, tc := range []struct {
		body    string
		cookie  *http.Cookie
		headers func(http.Header)
		want    int
	}{
		{save, nil, archiveHeaders, 401}, {save, c, nil, 403},
		{prefix + `}`, c, archiveHeaders, 400}, {prefix + `,"target":null}`, c, archiveHeaders, 400},
		{prefix + `,"target":"http://example.org"}`, c, archiveHeaders, 400},
		{prefix + `,"url":"http://example.org","target":""}`, c, archiveHeaders, 400},
		{save, c, archiveHeaders, 200}, {strings.Replace(save, rev, openwrt.Revision("old"), 1), c, archiveHeaders, 412},
		{prefix + `,"target":""}`, c, archiveHeaders, 200},
	} {
		if w := settingRequest(h, tc.cookie, proxyPath, "POST", tc.body, tc.headers); w.Code != tc.want {
			t.Fatal(tc.body, w.Code, w.Body)
		}
	}
	if len(targets) != 2 || targets[0] != programSubscription || targets[1] != "" {
		t.Fatal(targets)
	}
}

func TestUpdateProxySelection(t *testing.T) {
	u := &fakeUpdater{}
	h, call := testUpdate(t, u, "1.9.4")
	var logs bytes.Buffer
	h.logs = diagnostics.New(io.Discard, &logs)
	current := programSubscription
	var offline bool
	var attempts int
	h.proxy = &proxyFixture{updateProxy: func(_ context.Context, id string) (*url.URL, error) {
		attempts++
		if id != current {
			return nil, proxy.ErrChanged
		}
		if offline {
			return nil, proxy.ErrOffline
		}
		return &url.URL{Scheme: "http", Host: "127.0.0.1:19056", User: url.UserPassword("capybara", "private-password")}, nil
	}}
	for _, invalid := range []string{
		`{"action":"check","target":null}`, `{"action":"check","target":"https://other.invalid"}`,
		`{"action":"check","target":"","target":""}`, `{"action":"restart","version":"1.10.1","target":""}`,
	} {
		call(invalid, 400)
	}
	if attempts != 0 {
		t.Fatal("malformed request reached proxy")
	}
	call(checkBody, 409)
	offline = true
	call(checkProxyBody, 424)
	if got := call("", 200); got.State != "idle" || u.checks != 0 {
		t.Fatal(got)
	}
	offline = false
	u.checkErr = update.ErrNetwork
	call(checkProxyBody, 202)
	waitUpdate(t, h)
	if got := call("", 200); got.State != "failed" || got.Reason != "proxy" {
		t.Fatal(got)
	}
	u.checkErr = nil
	call(checkProxyBody, 202)
	waitUpdate(t, h)
	// 另一端更换出口后, 下载前需重新核对. 本地重启仅依赖已确认的版本和文件.
	current = programGroup
	call(downloadBody, 409)
	call(strings.Replace(downloadProxyBody, programGroup, programSubscription, 1), 409)
	offline = true
	call(downloadProxyBody, 424)
	if got := call("", 200); u.downloads != 0 || got.State != "available" {
		t.Fatal(got)
	}
	offline = false
	call(downloadProxyBody, 202)
	waitUpdate(t, h)
	status, _ := json.Marshal(call("", 200))
	offline = true
	before := attempts
	call(restartBody, 202)
	waitUpdate(t, h)
	if attempts != before || u.restarts != 1 || u.checks != 2 || u.downloads != 1 {
		t.Fatal(attempts, before, u)
	}
	for _, secret := range []string{"private-password", "127.0.0.1:19056"} {
		if strings.Contains(logs.String(), secret) || strings.Contains(string(status), secret) {
			t.Fatal("proxy details exposed")
		}
	}
}

func TestUpdateRequiresHigherVersion(t *testing.T) {
	for _, current := range []string{"1.10.1", "1.10.01", "2.0.0"} {
		u := &fakeUpdater{}
		h, call := testUpdate(t, u, current)
		call(checkBody, 202)
		waitUpdate(t, h)
		// 即使遗留的可用或已下载状态与版本不符, 最终切换也只接受更高版本.
		h.updates.status.State = "available"
		call(downloadBody, 409)
		h.updates.status.State = "ready"
		call(restartBody, 409)
		if u.restarts != 0 || u.downloads != 0 {
			t.Fatal(current)
		}
	}
}
