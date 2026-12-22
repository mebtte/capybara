package proxy

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

type coreRoundTrip func(*http.Request) *http.Response

func (f coreRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r), nil
}

func fakeController(t *testing.T, f func(string) (int, string)) controller {
	t.Helper()
	api := localController(coreExample())
	client := *coreHTTP
	client.Transport = coreRoundTrip(func(req *http.Request) *http.Response {
		if req.URL.Host != Controller || req.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("控制器地址或认证异常")
		}
		status, body := f(req.Method + " " + req.URL.RequestURI())
		return &http.Response{Request: req, Body: io.NopCloser(strings.NewReader(body)), StatusCode: status}
	})
	api.http = &client
	return api
}

const testVersion = `{"meta":true,"version":"1.19.35"}`

func TestCoreRead(t *testing.T) {
	c := coreExample()
	c.Groups[2].Members = []Member{{Subscription: "s1", All: true}}
	api := fakeController(t, func(key string) (int, string) {
		switch key {
		case "GET /version":
			return 200, testVersion
		case "GET /providers/proxies":
			return 200, `{"providers":{"src-s1":{"updatedAt":"2025-01-01T00:00:00Z",
                "subscriptionInfo":{"Upload":42,"Download":61,"Total":4096,"Expire":1800000000},
                "proxies":[{"name":"s1:HK","alive":true,"history":[{"delay":41},{"delay":33}]},
                {"name":"s1:US","alive":true,"extra":{"https://www.gstatic.com/generate_204":{"alive":false}}},
                {"name":"s2:cross"}]}}}`
		case "GET /providers/rules":
			return 200, `{"providers":{
            "domain-cn":{"updatedAt":"2025-01-01T00:00:00Z","ruleCount":1024},
            "ip-cn":{"updatedAt":"2025-01-02T00:00:00Z","ruleCount":142}}}`
		case "GET /proxies":
			return 200, `{"proxies":{"s1":{"now":"s1:HK"},"s2":{"now":"REJECT"},"g1":{"now":"s1:HK"},"g2":{"now":"DIRECT"},"g3":{"now":"s1:US"}}}`
		case "GET /traffic":
			return 200, "{\"up\":134,\"down\":201}\n{\"up\":2,\"down\":3}"
		}
		t.Error("意外请求", key)
		return 500, ""
	})
	s := State{Groups: slices.Clone(c.Groups), Subscriptions: slices.Clone(c.Subscriptions)}
	api.read(t.Context(), c, &s)
	sub := s.Subscriptions[0]
	if !s.Service.Running || s.Service.Upload != 134 || s.Service.Download != 201 || s.Rules.UpdatedAt != 1735689600 {
		t.Fatal(s)
	}
	if len(sub.Nodes) != 2 || sub.Nodes[0].Name != "HK" || sub.Nodes[0].Delay != 33 || sub.Nodes[1].Alive {
		t.Fatal(sub.Nodes)
	}
	if sub.Current != "HK" || sub.Used != 103 || sub.Total != 4096 || sub.ExpiresAt != 1800000000 || sub.NextAt != sub.UpdatedAt+86400 {
		t.Fatal(sub)
	}
	if s.Groups[0].CurrentSubscription != "s1" || s.Groups[0].Current != "HK" || s.Groups[1].Current != "" {
		t.Fatal(s.Groups)
	}
	if g := s.Groups[2]; g.CurrentSubscription != "s1" || g.Current != "US" {
		t.Fatal(g)
	}
	other := s.Subscriptions[1]
	if other.Error == "" || other.Current != "" || other.NextAt != 0 {
		t.Fatal(other)
	}
	if time.Now().Unix() > sub.NextAt+300 && (sub.Error == "" || s.Rules.Error == "") {
		t.Fatal("未提示更新超期")
	}
}

func TestCoreFixedActions(t *testing.T) {
	c := coreExample()
	var actions []string
	api := fakeController(t, func(key string) (int, string) {
		if key == "GET /version" {
			return 200, testVersion
		}
		actions = append(actions, key)
		if key == "PUT /providers/proxies/src-s2" {
			return 503, "upstream error: url?token=secret"
		}
		return 204, ""
	})
	for _, a := range []string{"refresh", "test", "refresh-rules"} {
		if err := api.act(t.Context(), c, a, "s1"); err != nil {
			t.Fatal(a, err)
		}
	}
	if err := api.act(t.Context(), c, "refresh", "s2"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
	if err := api.act(t.Context(), c, "test", "../path"); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if err := api.act(t.Context(), c, "anything", "s1"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	c.Version = "v1.0.0"
	if err := api.act(t.Context(), c, "refresh", "s1"); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	if !slices.Equal(actions, []string{"PUT /providers/proxies/src-s1", "GET /providers/proxies/src-s1/healthcheck", "PUT /providers/rules/domain-cn", "PUT /providers/rules/ip-cn", "PUT /providers/proxies/src-s2"}) {
		t.Fatal(actions)
	}
}
