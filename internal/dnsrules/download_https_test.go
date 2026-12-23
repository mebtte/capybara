package dnsrules

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// 本机模拟出口接受 CONNECT, 在隧道内使用测试域名证书. 客户端按订阅域名核验证书.
func TestFeedHTTPSProxy(t *testing.T) {
	origin := httptest.NewTLSServer(nil)
	origin.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testFeedTarget+":secret"))
		if r.Method != http.MethodConnect || r.Host != "feed.example.com:443" || r.Header.Get("Proxy-Authorization") != auth {
			http.Error(w, "unexpected CONNECT", http.StatusForbidden)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		tunnel := tls.Server(conn, origin.TLS)
		defer tunnel.Close()
		req, err := http.ReadRequest(bufio.NewReader(tunnel))
		if err != nil || req.Host != "feed.example.com" || req.URL.RequestURI() != "/list" || req.Header.Get("Proxy-Authorization") != "" {
			t.Error("HTTPS 订阅地址或认证隔离异常", err)
			return
		}
		io.WriteString(tunnel, "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\nads.example\n")
	}))
	defer proxy.Close()
	u, _ := url.Parse(proxy.URL)
	u.User = url.UserPassword(testFeedTarget, "secret")
	client, err := feedClient(t.Context(), &testFeedProxy{endpoint: u}, testFeedTarget)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}
	res, err := client.Get("https://feed.example.com/list")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	rows, _, err := parseFeed(t.Context(), res.Body, "domains", "block")
	if err != nil || len(rows) != 1 || rows[0].Name != "ads.example" {
		t.Fatal(rows, err)
	}
}
