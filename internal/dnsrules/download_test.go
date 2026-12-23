package dnsrules

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testFeedTarget = "s0123456789abcdef"

type testFeedProxy struct {
	endpoint              *url.URL
	locked, running, fail bool
}

func (p *testFeedProxy) LockDoHOutlets(_ context.Context, ids []string, running bool) (map[string]*url.URL, func(), error) {
	if p.fail || p.locked {
		return nil, nil, errors.New("offline")
	}
	p.locked, p.running = true, running
	return map[string]*url.URL{testFeedTarget: p.endpoint}, func() { p.locked = false }, nil
}

func TestFeedLocksAndTransport(t *testing.T) {
	release, err := LockFeedTargets(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := LockFeedTargets(t.Context(), nil, []string{testFeedTarget}); err == nil {
		t.Fatal("代理缺失")
	}
	u, _ := url.Parse("http://127.0.0.1:19057")
	u.User = url.UserPassword(testFeedTarget, "secret")
	p := &testFeedProxy{endpoint: u}
	release, err = LockFeedTargets(t.Context(), p, []string{testFeedTarget})
	if err != nil || !p.locked || p.running {
		t.Fatal(err, p)
	}
	release()
	if _, err := LockFeedTargets(t.Context(), p, []string{testFeedTarget, "g0123456789abcdef"}); err == nil || p.locked {
		t.Fatal("缺失出口时应释放锁")
	}
	client, err := feedClient(t.Context(), p, "")
	if err != nil || client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("直连应使用本机解析", err)
	}
	for _, raw := range []string{"http://127.0.0.1:19057", "https://s0123456789abcdef:secret@127.0.0.1:19057", "http://s0123456789abcdef:secret@10.0.0.1:19057", "http://other:secret@127.0.0.1:19057"} {
		p.endpoint, _ = url.Parse(raw)
		if _, err := feedClient(t.Context(), p, testFeedTarget); !errors.Is(err, errFeedTarget) || p.locked {
			t.Fatal(raw, err)
		}
	}
	p.fail = true
	if _, err := feedClient(t.Context(), p, testFeedTarget); !errors.Is(err, errFeedTarget) {
		t.Fatal(err)
	}
}

func TestFeedNetworkDestinations(t *testing.T) {
	for _, ip := range []string{"10.1.2.3:80", "[::1]:80", "[fe80::1]:443", "169.254.169.254:80", "127.0.0.1:3000", "100.64.1.2:80", "0.0.0.0:0", "[::ffff:127.0.0.1]:3000"} {
		if checkFeedIP("tcp", ip, nil) == nil {
			t.Fatal(ip)
		}
	}
	if err := checkFeedIP("tcp", "1.1.1.1:443", nil); err != nil {
		t.Fatal(err)
	}
	req := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Referer", "secret")
		return r
	}
	first := req("https://feed.example/list")
	for _, raw := range []string{"https://localhost/local", "http://feed.example/list", "https://user:pass@other.example", "https://[::1]/test"} {
		if err := feedRedirect(req(raw), []*http.Request{first}); err == nil {
			t.Fatal(raw)
		}
	}
	next := req("https://download.example/file")
	if err := feedRedirect(next, []*http.Request{first}); err != nil || next.Header.Get("Referer") != "" {
		t.Fatal("来源泄露", err)
	}
	if err := feedRedirect(next, []*http.Request{first, next, next, next}); err == nil {
		t.Fatal("重定向次数超限")
	}
}

// 用内存中的代理服务检查实际 HTTP 请求. 域名为保留的 .invalid, 直连或错误回退会失败.
func TestFetchThroughProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testFeedTarget+":proxy-secret"))
		if r.Header.Get("Proxy-Authorization") != auth || r.Host != "feed.invalid" || r.Method != http.MethodGet {
			w.WriteHeader(407)
			return
		}
		switch r.URL.Path {
		case "/feed":
			io.WriteString(w, "||ads.example^\nignored option\n")
		case "/missing":
			w.WriteHeader(404)
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "example.com\n")
		case "/redirect":
			http.Redirect(w, r, "http://127.0.0.1:8080/", http.StatusFound)
		case "/huge":
			w.Header().Set("Content-Length", "33554432")
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer proxy.Close()
	u, _ := url.Parse(proxy.URL)
	u.User = url.UserPassword(testFeedTarget, "proxy-secret")
	p := &testFeedProxy{endpoint: u}
	s := Subscription{Name: "广告", Format: "auto", Action: "block", URL: "http://feed.invalid/feed?token=secret", Target: testFeedTarget}
	rows, skipped, err := Fetch(t.Context(), p, s)
	if err != nil || p.locked || !p.running || len(rows) != 1 || rows[0].Name != "ads.example" || skipped != 1 {
		t.Fatal(err, rows, p)
	}
	for _, path := range []string{"missing", "html", "redirect", "huge", "empty"} {
		s.URL = "http://feed.invalid/" + path + "?token=secret"
		if rows, _, err := Fetch(t.Context(), p, s); err == nil || rows != nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(path, err)
		}
	}
}
