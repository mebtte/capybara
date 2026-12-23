package doh

import (
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestProbeProxyRouting(t *testing.T) {
	p := Provider{Name: "proxy", URL: "https://example.com/dns-query", Target: "s0123456789abcdef", Bootstrap: []string{}}
	req := TestRequest{Providers: []Provider{p}}
	if results, err := Test(t.Context(), req); err != nil || results[0].Reason != "proxy" {
		t.Fatal(results, err)
	}
	for _, raw := range []string{"http://127.0.0.1:8888", "http://user:pass@192.168.1.1:8888", "socks5://user:pass@127.0.0.1:8888"} {
		endpoint, _ := url.Parse(raw)
		if probeClient(p, endpoint) != nil {
			t.Fatal("accepted proxy", raw)
		}
	}
	var calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	endpoint, _ := url.Parse(proxy.URL)
	endpoint.User = url.UserPassword("user", "incorrect")
	req.Providers = append(req.Providers, Provider{Name: "missing", URL: "https://other.example/dns-query", Target: "g0123456789abcdef", Bootstrap: []string{}})
	results, err := TestWithProxies(t.Context(), req, map[string]*url.URL{p.Target: endpoint})
	if err != nil || results[0].Reason != "proxy" || results[1].Reason != "proxy" || calls.Load() != 1 {
		t.Fatal(results, err, calls.Load())
	}
	direct := probeClient(Default().Providers[0], endpoint)
	tr := direct.Transport.(*http.Transport)
	if tr.Proxy != nil || tr.DialContext == nil {
		t.Fatal("直连应通过引导 DNS 访问服务商")
	}
}

// 使用真实的回环 CONNECT 和 TLS 服务, 核对代理认证, 服务商域名与 DNS 应答.
func TestProbeProxyConnect(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.TLS.ServerName != "example.com" ||
			r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected origin host or credentials")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/dns-query", http.StatusTemporaryRedirect)
			return
		}
		var msg dnsmessage.Message
		body, _ := io.ReadAll(r.Body)
		if msg.Unpack(body) != nil || len(msg.Questions) != 1 || msg.Questions[0].Name.String() != "test.example." {
			t.Error("invalid query")
			return
		}
		msg.Response = true
		reply, _ := msg.Pack()
		w.Header().Set("Content-Type", mimeDNS)
		w.Write(reply)
	}))
	defer origin.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "example.com:443" ||
			r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("user:secret")) {
			t.Error("unexpected CONNECT request")
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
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
	endpoint, _ := url.Parse(proxy.URL)
	endpoint.User = url.UserPassword("user", "secret")
	p := Provider{Name: "proxy", URL: "https://example.com/dns-query", Target: "g0123456789abcdef", Bootstrap: []string{}}
	client := probeClient(p, endpoint)
	defer client.CloseIdleConnections()
	client.Transport.(*http.Transport).TLSClientConfig = origin.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	if result := probe(t.Context(), p, "test.example", client); result.Reason != "" {
		t.Fatal(result)
	}
	p.URL = "https://example.com/redirect"
	if result := probe(t.Context(), p, "test.example", client); result.Reason != "http" {
		t.Fatal(result)
	}
}
