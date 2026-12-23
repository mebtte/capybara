package update

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

// 使用本机 TLS 站点模拟发布接口, 包下载和 CDN. 通过真实 CONNECT 握手核对每跳的出口与认证.
func TestGitHubUpdateProxy(t *testing.T) {
	archive := packageAsset(t, "program", "capybara")
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Authorization") != "" {
			t.Error("proxy credentials forwarded")
		}
		switch r.Host {
		case "api.github.com":
			io.WriteString(w, metadata(archive))
		case "github.com":
			http.Redirect(w, r, "https://release-assets.githubusercontent.com/asset", http.StatusFound)
		case "release-assets.githubusercontent.com":
			io.WriteString(w, archive)
		default:
			t.Error(r.Host)
		}
	}))
	defer origin.Close()

	var mu sync.Mutex
	var targets []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("user:secret")) {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		mu.Lock()
		targets = append(targets, r.Host)
		mu.Unlock()
		dst, err := net.Dial("tcp", origin.Listener.Addr().String())
		if err != nil {
			t.Error(err)
			return
		}
		defer dst.Close()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go io.Copy(dst, conn)
		io.Copy(conn, dst)
	}))
	defer proxy.Close()

	c := NewClient()
	transport := c.http.Transport.(*http.Transport)
	transport.TLSClientConfig = origin.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	transport.TLSClientConfig.ServerName = "example.com"
	endpoint, _ := url.Parse(proxy.URL)
	endpoint.User = url.UserPassword("user", "secret")
	// 所有连接限于测试站点. 只有显式切回直连后的最后一次请求允许直达.
	direct := false
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if direct && addr == "api.github.com:443" {
			addr = origin.Listener.Addr().String()
		} else if direct || addr != endpoint.Host {
			t.Error("unexpected route", addr)
			return nil, ErrNetwork
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	ctx := WithProxy(t.Context(), endpoint)
	r, err := c.Latest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	if err := c.Download(ctx, r, writeTo(&body), nil); err != nil || body.String() != "program" {
		t.Fatal(body.String(), err)
	}
	bad, _ := url.Parse(proxy.URL)
	if _, err := c.Latest(WithProxy(t.Context(), bad)); err != ErrNetwork {
		t.Fatal("failed proxy was bypassed", err)
	}
	direct = true
	if _, err := c.Latest(t.Context()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(targets, []string{"api.github.com:443", "github.com:443", "release-assets.githubusercontent.com:443"}) {
		t.Fatal(targets)
	}
}
