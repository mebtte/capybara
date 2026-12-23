package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/doh"
)

type dohFixture struct {
	status     doh.Status
	apply      func(context.Context, doh.Command) error
	probe      func(context.Context, doh.TestRequest) ([]doh.Result, error)
	recoverDNS func(context.Context) error
}

func (f *dohFixture) DoH(context.Context) (doh.Status, error) { return f.status, nil }

func (f *dohFixture) ApplyDoH(ctx context.Context, cmd doh.Command) error {
	return f.apply(ctx, cmd)
}

func (f *dohFixture) TestDoH(ctx context.Context, req doh.TestRequest) ([]doh.Result, error) {
	return f.probe(ctx, req)
}

func (f *dohFixture) RecoverDoH(ctx context.Context) error {
	if f.recoverDNS == nil {
		return nil
	}
	return f.recoverDNS(ctx)
}

const (
	dohSetupPath      = dohPath + "/setup"
	dohTestPath       = dohPath + "/test"
	dohRevision       = "0123456789abcdef0123456789abcdef"
	dohProvidersField = `"providers":[{"name":"私有服务","url":"https://doh.example.com/private-key","bootstrap":["1.1.1.1"]}]`
	dohProbe          = `{"domain":"test.example.com",` + dohProvidersField + `}`
	dohInstall        = `{"revision":"` + dohRevision + `","action":"install","config":{"enabled":true,"fallback":true,"strategy":"auto",` + dohProvidersField + `}}`
)

func TestDoHAuthorization(t *testing.T) {
	h, f, c := newCleanupAPI(t)
	f.status = doh.Status{State: "missing", Config: doh.Default(), Revision: dohRevision}
	f.apply = func(context.Context, doh.Command) error {
		t.Error("意外执行安装")
		return doh.ErrInvalid
	}
	f.probe = func(context.Context, doh.TestRequest) ([]doh.Result, error) {
		t.Error("意外执行探测")
		return nil, doh.ErrInvalid
	}
	cross := func(header http.Header) { header.Set("Origin", "https://another.invalid") }
	for _, tc := range []struct {
		path, method, body string
		cookie             *http.Cookie
		headers            func(http.Header)
		want               int
	}{
		{dohPath, "GET", "", nil, nil, 401},
		{dohPath, "POST", dohInstall, c, archiveHeaders, 405},
		{dohPath, "GET", "", c, cross, 403},
		{dohSetupPath, "GET", "", nil, nil, 401},
		{dohSetupPath, "GET", "", c, cross, 403},
		{dohSetupPath, "GET", "{}", c, nil, 400},
		{dohSetupPath, "POST", dohInstall, nil, archiveHeaders, 401},
		{dohSetupPath, "POST", dohInstall, c, nil, 403},
		{dohSetupPath, "POST", dohInstall, c, func(h http.Header) { archiveHeaders(h); cross(h) }, 403},
		{dohSetupPath + "?package=other", "POST", dohInstall, c, archiveHeaders, 400},
		{dohTestPath, "GET", "", c, nil, 405},
		{dohTestPath, "POST", dohProbe, nil, archiveHeaders, 401},
		{dohTestPath, "POST", dohProbe, c, nil, 403},
		{dohTestPath, "POST", dohProbe, c, func(h http.Header) { archiveHeaders(h); cross(h) }, 403},
		{dohTestPath, "POST", `{` + dohProvidersField + `,"domain":null}`, c, archiveHeaders, 400},
		{dohTestPath, "POST", `{` + dohProvidersField + `,"domain":"local"}`, c, archiveHeaders, 400},
	} {
		w := settingRequest(h, tc.cookie, tc.path, tc.method, tc.body, tc.headers)
		if w.Code != tc.want {
			t.Errorf("%s %s got %d want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	for _, pair := range [][2]string{
		{dohRevision, ""},
		{`"action":"install",`, ""},
		{"install", "other"},
		{`"enabled":true,`, ""},
		{`"enabled":true`, `"enabled":false`},
		{`"fallback":true`, `"fallback":null`},
		{`"fallback":true,`, ""},
		{`"strategy":"auto",`, ""},
		{`"strategy":`, `"strategy":"ordered","strategy":`},
		{dohProvidersField, `"providers":[]`},
		{`"name":"私有服务",`, ""},
		{`"name":`, `"name":"other","name":`},
		{`"url":"https://doh.example.com/private-key",`, ""},
		{`"url":`, `"package":"other","url":`},
		{`,"bootstrap":["1.1.1.1"]`, ""},
		{`"bootstrap":`, `"Bootstrap":`},
		{"https://", "http://"},
		{"1.1.1.1", "127.0.0.1"},
		{"私有服务", `\ud800`},
		{"私有服务", strings.Repeat("x", dohInputLimit)},
	} {
		if w := settingRequest(h, c, dohSetupPath, "POST", strings.Replace(dohInstall, pair[0], pair[1], 1), archiveHeaders); w.Code != 400 {
			t.Errorf("修改 %q 后得到 HTTP %d", pair[0], w.Code)
		}
	}
	checkSetup(t, settingRequest(h, c, dohSetupPath, "GET", "", nil), 200, "idle", "")
	w := settingRequest(h, c, dohPath, "GET", "", nil)
	var status doh.Status
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.Revision != dohRevision || status.State != "missing" || !status.Config.Fallback || status.Config.Enabled {
		t.Fatal(w.Code, w.Body)
	}
}

func TestDoHProviderLimit(t *testing.T) {
	h, f, c := newCleanupAPI(t)
	calls := 0
	f.probe = func(_ context.Context, req doh.TestRequest) ([]doh.Result, error) {
		calls++
		return make([]doh.Result, len(req.Providers)), nil
	}
	var req doh.TestRequest
	for i := range 9 {
		req.Providers = append(req.Providers, doh.Provider{
			Name: fmt.Sprintf("DNS %d", i), URL: fmt.Sprintf("https://doh%d.example.com/", i), Bootstrap: []string{"1.1.1.1"},
		})
		if i < 7 {
			continue
		}
		body, _ := json.Marshal(req)
		w := settingRequest(h, c, dohTestPath, "POST", string(body), archiveHeaders)
		if i == 7 && w.Code != 200 || i == 8 && w.Code != 400 || calls != 1 {
			t.Fatalf("%d 个服务商得到 HTTP %d, 调用 %d 次", i+1, w.Code, calls)
		}
	}
}

func TestDoHProxyTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, c := newCleanupAPI(t)
		const target = "g0123456789abcdef"
		check := func(list []doh.Provider) {
			t.Helper()
			if len(list) != 1 || list[0].Target != target || list[0].Bootstrap == nil || len(list[0].Bootstrap) != 0 {
				t.Error(list)
			}
		}
		f.probe = func(_ context.Context, q doh.TestRequest) ([]doh.Result, error) {
			check(q.Providers)
			return []doh.Result{{Reason: "proxy"}}, nil
		}
		f.apply = func(_ context.Context, cmd doh.Command) error {
			check(cmd.Config.Providers)
			return fmt.Errorf("private: %w", doh.ErrProxy)
		}
		submit := func(path, body, fields string) *httptest.ResponseRecorder {
			return settingRequest(h, c, path, "POST", strings.Replace(body, `"bootstrap":["1.1.1.1"]`, fields, 1), archiveHeaders)
		}
		for _, fields := range []string{
			`"bootstrap":[]`,
			`"target":"` + target + `"`,
			`"bootstrap":null,"target":"` + target + `"`,
			`"bootstrap":[],"target":"` + target + `","target":"` + target + `"`,
			`"bootstrap":["1.1.1.1"],"target":null`,
			`"bootstrap":["1.1.1.1"],"target":1`,
			`"bootstrap":["1.1.1.1"],"target":"http://127.0.0.1:8080"`,
			`"bootstrap":["1.1.1.1"],"Target":"` + target + `"`,
		} {
			if submit(dohTestPath, dohProbe, fields).Code != 400 || submit(dohSetupPath, dohInstall, fields).Code != 400 {
				t.Fatal("accepted", fields)
			}
		}
		const fields = `"bootstrap":[],"target":"` + target + `"`
		if w := submit(dohTestPath, dohProbe, fields); w.Code != 200 || !strings.Contains(w.Body.String(), `"reason":"proxy"`) {
			t.Fatal(w.Code, w.Body)
		}
		checkSetup(t, submit(dohSetupPath, dohInstall, fields), 202, "running", "")
		synctest.Wait()
		checkSetup(t, settingRequest(h, c, dohSetupPath, "GET", "", nil), 200, "failed", "proxy")
	})
}

func TestDoHProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, f, c := newCleanupAPI(t)
		f.probe = func(ctx context.Context, q doh.TestRequest) ([]doh.Result, error) {
			if len(q.Providers) != 1 || q.Providers[0].Name != "私有服务" {
				t.Error(q)
			}
			if q.Domain != "" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return []doh.Result{{LatencyMs: 17, Addresses: []string{"1.2.3.4"}}}, nil
		}
		done := make(chan int, 1)
		go func() { done <- settingRequest(h, c, dohTestPath, "POST", dohProbe, archiveHeaders).Code }()
		synctest.Wait()
		if w := settingRequest(h, c, dohTestPath, "POST", dohProbe, archiveHeaders); w.Code != 429 {
			t.Error(w.Code)
		}
		time.Sleep(10 * time.Second)
		if code := <-done; code != 504 {
			t.Fatal(code)
		}
		w := settingRequest(h, c, dohTestPath, "POST", `{`+dohProvidersField+`}`, archiveHeaders)
		var output struct {
			Results []doh.Result `json:"results"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &output) != nil || len(output.Results) != 1 || output.Results[0].LatencyMs != 17 || !strings.Contains(w.Body.String(), "1.2.3.4") {
			t.Fatal(w.Code, w.Body)
		}
	})
}
