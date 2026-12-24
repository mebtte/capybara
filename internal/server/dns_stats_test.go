package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsstats"
	"capybara/internal/dnsstats/model"
)

func TestDNSStatsAccessAndRevision(t *testing.T) {
	device := dnsDevice{&fakeRouter{}}
	h := newHandler(t, device.fakeRouter).(*api)
	defer h.WaitForSetup()
	dir := t.TempDir()
	h.dns = dnsconfig.New(filepath.Join(dir, "config"), device, nil, nil)
	h.dnsStats = dnsstats.Collector{Dir: filepath.Join(dir, "run"), Rules: func(ctx context.Context) (model.Snapshot, error) {
		token, _, err := h.dns.Enhanced(ctx, "", false)
		return model.Snapshot{Token: token, Since: time.Now().Unix(), Domains: []model.Ranking{{Name: "ads.example", Count: 7}}}, err
	}}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	path := dnsStatsPath
	if w := settingRequest(h, nil, path, "GET", "", nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, q := range []string{"?range=1h", "?range=24h", "?range=2d", "?range=1d&range=1d", "?other=1", "?range=%zz"} {
		if w := settingRequest(h, c, dnsStatsPath+q, "GET", "", nil); w.Code != 400 {
			t.Fatal(q, w.Code)
		}
	}
	call := func(body string, code int) dnsstats.Report {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		w := settingRequest(h, c, path, method, body, archiveHeaders)
		var result dnsstats.Report
		if w.Code != code || code == 200 && json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("got %d want %d", w.Code, code)
		}
		return result
	}
	initial := call("", 200)
	if initial.Enhanced || len(initial.Points) != 7 || initial.Step != 86400 || initial.Start.Hour() != 0 || initial.Domains == nil || len(initial.Domains) > 0 {
		t.Fatal(initial.Enhanced, len(initial.Points))
	}
	for _, days := range []int{1, 3, 7, 30, 90} {
		path = fmt.Sprintf("%s?range=%dd", dnsStatsPath, days)
		report := call("", 200)
		if len(report.Points) != days || report.Points[days-1].At != report.Start.Unix() {
			t.Fatal(days, len(report.Points), report.Start)
		}
	}
	cmd := func(rev string, on string) string { return fmt.Sprintf(`{"revision":%q,"enhanced":%s}`, rev, on) }
	on := cmd(initial.Revision, "true")
	if w := settingRequest(h, c, path, "POST", on, func(header http.Header) { archiveHeaders(header); header.Set("Origin", "https://other.test") }); w.Code != 403 {
		t.Fatal(w.Code)
	}
	call(cmd(initial.Revision, "null"), 400)
	active := call(on, 200)
	if !active.Enhanced || len(active.Domains) != 1 || active.Revision == initial.Revision {
		t.Fatal("未启用")
	}
	call(on, 412)
	disabled := call(cmd(active.Revision, "false"), 200)
	if disabled.Enhanced || len(disabled.Domains) != 0 || disabled.Revision == initial.Revision {
		t.Fatal("停用后仍可见")
	}
	call(on, 412)
	call(cmd(disabled.Revision, "true"), 200)
}
