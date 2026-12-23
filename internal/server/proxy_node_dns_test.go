package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/doh"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

type nodeDNSFixture struct {
	proxyFixture
	settings proxy.NodeDNS
}

func (f *nodeDNSFixture) State(context.Context) (proxy.State, error) {
	return proxy.State{NodeDNS: f.settings}, nil
}

func TestProxyNodeDNS(t *testing.T) {
	h, _, cookie := newCleanupAPI(t)
	fixture := &nodeDNSFixture{settings: proxy.NodeDNS{
		Strategy: "ordered", Providers: doh.Default().Providers[:2], Revision: openwrt.Revision("initial"),
	}}
	h.proxy = fixture
	const provider = `{"name":"DNS","url":"https://dns.example/dns-query","bootstrap":["1.1.1.1"]}`
	const fields = `"enabled":true,"fallback":false,"strategy":"auto","providers":[` + provider + `]`
	const prefix = `{"action":"node-dns","revision":"`
	body := prefix + fixture.settings.Revision + `",` + fields + `}`
	calls := 0
	fixture.action = func(q proxy.Command, _ io.Reader, progress func(proxy.Progress)) error {
		calls++
		if q.Action != "node-dns" || progress != nil {
			t.Error("节点 DNS 应同步保存", q)
		}
		if q.Revision != fixture.settings.Revision {
			return proxy.ErrChanged
		}
		fixture.settings = q.NodeDNS()
		fixture.settings.Revision = openwrt.Revision(fixture.settings)
		return nil
	}
	for _, tc := range []struct {
		cookie *http.Cookie
		edit   func(http.Header)
		want   int
	}{
		{nil, archiveHeaders, 401},
		{cookie, nil, 403},
		{cookie, func(h http.Header) { archiveHeaders(h); h.Set("Origin", "https://other.invalid") }, 403},
	} {
		if w := settingRequest(h, tc.cookie, proxyPath, "POST", body, tc.edit); w.Code != tc.want {
			t.Errorf("got %d want %d", w.Code, tc.want)
		}
	}
	for _, pair := range [][2]string{
		{fixture.settings.Revision, ""},
		{`"enabled":true,`, ""},
		{`"enabled":true`, `"enabled":null`},
		{`"fallback":false,`, ""},
		{`"fallback":false`, `"fallback":null`},
		{`"fallback":false`, `"fallback":false,"fallback":true`},
		{`"strategy":"auto",`, ""},
		{`"strategy":"auto",`, `"strategy":"auto","lastResult":"doh",`},
		{`"auto"`, `"fallback"`},
		{provider, ""},
		{provider, provider + "," + provider},
		{`"name":"DNS"`, `"name":"DNS","target":""`},
		{`"name":"DNS"`, `"name":"DNS","target":"s0123456789abcdef"`},
		{`"name":"DNS"`, `"name":"DNS","name":"other"`},
		{`"name":"DNS"`, `"name":"DNS","other":true`},
		{`"bootstrap"`, `"Bootstrap"`},
		{`["1.1.1.1"]`, `[]`},
		{"1.1.1.1", "127.0.0.1"},
		{"https://", "http://"},
	} {
		bad := strings.Replace(body, pair[0], pair[1], 1)
		if w := settingRequest(h, cookie, proxyPath, "POST", bad, archiveHeaders); w.Code != 400 {
			t.Errorf("无效设置得到 HTTP %d: %s", w.Code, bad)
		}
	}
	if calls != 0 {
		t.Fatal("无效请求进入写入流程")
	}
	want := proxy.NodeDNS{Enabled: true, Strategy: "auto", Providers: []doh.Provider{
		{Name: "DNS", URL: "https://dns.example/dns-query", Bootstrap: []string{"1.1.1.1"}},
	}}
	want.Revision = openwrt.Revision(want)
	for _, method := range []string{"POST", "GET"} {
		input := body
		if method == "GET" {
			input = ""
		}
		w := settingRequest(h, cookie, proxyPath, method, input, archiveHeaders)
		var state proxy.State
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil || !reflect.DeepEqual(state.NodeDNS, want) {
			t.Fatal(method, w.Code, w.Body)
		}
	}
	if w := settingRequest(h, cookie, proxyPath, "POST", body, archiveHeaders); w.Code != 412 {
		t.Fatal(w.Code, w.Body)
	}
}
