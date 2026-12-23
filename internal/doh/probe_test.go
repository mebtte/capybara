package doh

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestConfigValidation(t *testing.T) {
	c := Default()
	if !c.Valid() || c.Enabled || !c.Fallback || c.Strategy != "auto" {
		t.Fatal(c)
	}
	for _, test := range []func(*Config){
		func(c *Config) { c.Providers = nil },
		func(c *Config) { c.Providers[0].URL = "http://dns.example/" },
		func(c *Config) { c.Providers[0].URL = "https://root:pass@dns.example/" },
		func(c *Config) { c.Providers[0].URL = "https://127.0.0.1/" },
		func(c *Config) { c.Providers[0].URL = "https://[::1]:53/" },
		func(c *Config) { c.Providers[0].URL = "https://dns.example:0/" },
		func(c *Config) { c.Providers[0].Name = strings.Repeat("域", 41) },
		func(c *Config) { c.Providers[0].Name = c.Providers[1].Name },
		func(c *Config) { c.Providers[0].URL = c.Providers[1].URL },
		func(c *Config) { c.Providers[0].Bootstrap = []string{"::ffff:127.0.0.1"} },
		func(c *Config) { c.Providers[0].Bootstrap = []string{"192.168.1.1"} },
		func(c *Config) { c.Providers[0].Bootstrap = []string{"8.8.8.8", "8.8.8.8"} },
		func(c *Config) { c.Strategy = "other" },
	} {
		v := Default()
		test(&v)
		if v.Valid() {
			t.Fatalf("accepted %+v", v)
		}
	}
	req := TestRequest{Providers: c.Providers, Domain: "invalid..test"}
	if _, err := Test(t.Context(), req); err != ErrInvalid {
		t.Fatal(err)
	}
}

func TestProviderTarget(t *testing.T) {
	for _, tc := range []struct {
		target    string
		bootstrap []string
		valid     bool
	}{
		{"", []string{"1.1.1.1"}, true},
		{"", []string{}, false},
		{"s0123456789abcdef", []string{}, true},
		{"g0123456789abcdef", []string{"1.1.1.1"}, true},
		{"g0123456789abcdef", nil, false},
		{"g0123456789abcdef", []string{"127.0.0.1"}, false},
		{"g0123456789abcdef", []string{"1.1.1.1", "1.1.1.1"}, false},
		{"g0123456789abcdef", []string{"1.1.1.1", "1.1.1.2", "1.1.1.3", "1.1.1.4", "1.1.1.5"}, false},
		{"g0123456789abcde", []string{"1.1.1.1"}, false},
		{"g0123456789abcdeF", []string{"1.1.1.1"}, false},
		{"x0123456789abcdef", []string{"1.1.1.1"}, false},
		{"http://127.0.0.1:9000", []string{"1.1.1.1"}, false},
	} {
		c := Default()
		c.Providers[0].Target, c.Providers[0].Bootstrap = tc.target, tc.bootstrap
		if c.Valid() != tc.valid || (TestRequest{Providers: c.Providers}).Valid() != tc.valid {
			t.Errorf("target %q bootstrap %#v, want valid=%v", tc.target, tc.bootstrap, tc.valid)
		}
	}
}

// 独立 TLS 服务模拟真实 DoH, 核对请求格式、证书和返回问题. 全程使用回环地址.
func TestEncryptedQuery(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg dnsmessage.Message
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.Header.Get("Content-Type") != mimeDNS || r.Header.Get("Accept") != mimeDNS ||
			msg.Unpack(body) != nil || len(msg.Questions) != 1 || msg.Questions[0].Name.String() != "test.example." {
			t.Error("invalid query")
			w.WriteHeader(400)
			return
		}
		msg.Response = true
		w.Header().Set("Content-Type", mimeDNS)
		switch r.URL.Path {
		case "/wrong":
			msg.ID++
		case "/fail":
			msg.RCode = dnsmessage.RCodeServerFailure
		case "/nx":
			msg.RCode = dnsmessage.RCodeNameError
		case "/html":
			w.Header().Set("Content-Type", "text/html")
		case "/error":
			w.WriteHeader(500)
			return
		case "/cut":
			msg.Truncated = true
		default:
			msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: msg.Questions[0].Name, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}}}}
		}
		packet, err := msg.Pack()
		if err != nil {
			t.Error(err)
		}
		w.Write(packet)
	}))
	defer srv.Close()
	for path, want := range map[string]string{"/ok": "", "/nx": "", "/fail": "dns", "/wrong": "dns", "/html": "http", "/error": "http", "/cut": "dns"} {
		p := Provider{URL: srv.URL + path}
		result := probe(t.Context(), p, "test.example", srv.Client())
		if result.Reason != want || path == "/ok" && !slices.Equal(result.Addresses, []string{"192.0.2.1"}) || want == "" && result.LatencyMs < 1 {
			t.Fatal(path, result)
		}
	}
	invalid := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{ServerName: "different.example"}}}
	if result := probe(t.Context(), Provider{URL: srv.URL}, "test.example", invalid); result.Reason != "tls" {
		t.Fatal(result)
	}
}
