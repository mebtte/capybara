package webdav

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSignedDownload(t *testing.T) {
	file := new(testFile)
	// 用本机 HTTPS 站点模拟两跳签名下载, 包括 CDN 在同一主机不同端口的情形.
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" || r.Referer() != "" {
			t.Error("forwarded WebDAV method, credentials or previous URL")
			w.WriteHeader(403)
			return
		}
		switch r.RequestURI {
		case "/first?sign=secret":
			http.Redirect(w, r, "/file?sign=a%2Fb%3D", http.StatusTemporaryRedirect)
		case "/file?sign=a%2Fb%3D":
			file.serve(w, r)
		default:
			t.Errorf("unexpected download path %s", r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer cdn.Close()
	// 测试专用连接池信任临时证书, 真实连接池的地址限制单独验证.
	original := downloadTransport
	downloadTransport = cdn.Client().Transport.(*http.Transport)
	defer func() { downloadTransport = original }()

	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "user" || pass != "password" {
			w.WriteHeader(401)
			return
		}
		if r.Method == http.MethodGet {
			http.Redirect(w, r, cdn.URL+"/first?sign=secret", http.StatusFound)
			return
		}
		file.serve(w, r)
	}))
	defer dav.Close()
	cfg := Config{dav.URL + "/webdav/", "user", "password"}
	if err := cfg.Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := cfg.WriteHosts(t.Context(), []byte("hosts"), ""); err != nil {
		t.Fatal(err)
	}
	data, tag, err := cfg.ReadHosts(t.Context())
	if err != nil || string(data) != "hosts" || tag != `"3"` {
		t.Fatal(string(data), tag, err)
	}
	if err := cfg.WriteHosts(t.Context(), []byte("stale"), `"2"`); err != ErrChanged {
		t.Fatal(err)
	}
}

func TestRedirectFailures(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		calls        int32
		want         string
	}{
		{"loop", "/again?sign=secret", 4, errRedirect.Error()},
		{"userinfo", "http://user:secret@{host}/other", 1, errRedirect.Error()},
		{"local", "https://{host}/secret", 1, errRedirect.Error()},
		{"expired", "/expired?sign=secret", 2, "HTTP 404"},
		{"weak", "/weak?sign=secret", 2, errETag.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				switch r.URL.Path {
				case "/expired":
					http.Error(w, "secret", 404)
				case "/weak":
					w.Header().Set("ETag", `W/"weak"`)
				default:
					http.Redirect(w, r, strings.ReplaceAll(tc.target, "{host}", r.Host), 303)
				}
			}))
			defer srv.Close()
			_, _, err := (Config{Address: srv.URL}).Read(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") || calls.Load() != tc.calls {
				t.Fatal(err, calls.Load())
			}
		})
	}
}

func TestOriginalFileETag(t *testing.T) {
	for _, cdnTag := range []string{"", `"download"`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/proxy-rules.json":
				w.Header().Set("ETag", `"original"`)
				http.Redirect(w, r, "/hop", 302)
			case "/hop":
				w.Header().Set("ETag", `"temporary"`)
				http.Redirect(w, r, "/file", 307)
			default:
				if cdnTag != "" {
					w.Header().Set("ETag", cdnTag)
				}
				w.Write([]byte("rules"))
			}
		}))
		data, tag, err := (Config{Address: srv.URL}).Read(t.Context())
		srv.Close()
		if err != nil || tag != `"original"` || string(data) != "rules" {
			t.Fatal(tag, string(data), err)
		}
	}
}

func TestDownloadAddress(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "0.0.0.0", "10.0.0.1", "100.64.0.1", "169.254.169.254", "[::1]", "[::ffff:192.168.1.1]", "[fd00::1]", "[fe80::1]"} {
		if checkDownloadIP("tcp", addr+":443", nil) != errRedirect {
			t.Errorf("accepted local download from %s", addr)
		}
	}
	for _, addr := range []string{"1.1.1.1", "[2606:4700:4700::1111]"} {
		if err := checkDownloadIP("tcp", addr+":443", nil); err != nil {
			t.Fatal(addr, err)
		}
	}
}

func TestWriteRedirects(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/test.json" {
				t.Errorf("followed %d with %s", code, r.Method)
			}
			http.Redirect(w, r, "/other?sign=secret", code)
		}))
		c := Config{Address: srv.URL}
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			if _, err := c.request(t.Context(), method, "test.json", nil, ""); err == nil || strings.Contains(err.Error(), "secret") {
				t.Errorf("%s %d: %v", method, code, err)
			}
		}
		srv.Close()
	}
}
