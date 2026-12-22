package webdav

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// 每次写入都在服务器端原子核对前置条件, 模拟多台路由器共用一个 WebDAV 文件.
type testFile struct {
	mu     sync.Mutex
	data   []byte
	rev    int
	ignore string
}

func (f *testFile) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tag := fmt.Sprintf(`"%d"`, f.rev)
	switch r.Method {
	case http.MethodGet:
		if f.data == nil {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("ETag", tag)
		w.Write(f.data)
	case http.MethodPut:
		match, create := r.Header.Get("If-Match"), r.Header.Get("If-None-Match")
		if (match == "") == (create == "") || (create != "" && create != "*") {
			w.WriteHeader(400)
			return
		}
		if (create != "" && f.data != nil && f.ignore != "If-None-Match") ||
			(match != "" && match != tag && f.ignore != "If-Match") {
			w.WriteHeader(412)
			return
		}
		f.rev++
		f.data, _ = io.ReadAll(r.Body)
		if create != "" {
			w.WriteHeader(201)
		} else {
			w.WriteHeader(204)
		}
	case http.MethodDelete:
		f.data = nil
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

func TestConcurrentWrites(t *testing.T) {
	file := new(testFile)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if r.URL.EscapedPath() != "/a%20b/proxy-rules.json" || !ok || user != "foo" || pass != "bar:baz" {
			w.WriteHeader(403)
			return
		}
		file.serve(w, r)
	}))
	defer server.Close()
	c := Config{server.URL + "/a%20b", "foo", "bar:baz"}
	if _, _, err := c.Read(t.Context()); err != ErrMissing {
		t.Fatalf("missing: %v", err)
	}
	var tag string
	for round := 1; round <= 2; round++ {
		result := make(chan error, 2)
		for _, data := range []string{"A", "B"} {
			go func() { result <- c.Write(t.Context(), []byte(data), tag) }()
		}
		a, b := <-result, <-result
		if !(a == nil && b == ErrChanged || b == nil && a == ErrChanged) {
			t.Fatalf("round %d: %v, %v", round, a, b)
		}
		data, next, err := c.Read(t.Context())
		if err != nil || (string(data) != "A" && string(data) != "B") || next == tag {
			t.Fatalf("read %q, %q, %v", data, next, err)
		}
		tag = next
	}
}

func TestNoRedirectOrDetails(t *testing.T) {
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed redirect")
	}))
	defer dest.Close()
	for _, status := range []int{301, 307, 401, 403, 500} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", dest.URL+"/secret")
			w.WriteHeader(status)
			w.Write([]byte("secret"))
		}))
		c := Config{server.URL + "/secret", "secret", "secret"}
		_, _, err := c.Read(t.Context())
		server.Close()
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("status %d: %v", status, err)
		}
		if _, _, err := c.Read(t.Context()); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("network error: %v", err)
		}
	}
}

func TestHostsIndependentOfRules(t *testing.T) {
	files := map[string]*testFile{
		"/hosts.json":       {},
		"/proxy-rules.json": {},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		file := files[r.URL.Path]
		if file == nil || !ok || user != "user" || pass != "" {
			w.WriteHeader(403)
			return
		}
		file.serve(w, r)
	}))
	defer server.Close()
	c := Config{Address: server.URL, Username: "user"}
	ctx := t.Context()
	if err := c.Write(ctx, []byte("rules"), ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ReadHosts(ctx); err != ErrMissing {
		t.Fatal(err)
	}
	if err := c.WriteHosts(ctx, []byte("hosts"), ""); err != nil {
		t.Fatal(err)
	}
	hosts, tag, err := c.ReadHosts(ctx)
	if err != nil || string(hosts) != "hosts" {
		t.Fatalf("read hosts: %q, %v", hosts, err)
	}
	if err := c.WriteHosts(ctx, []byte("updated"), tag); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteHosts(ctx, []byte("stale"), tag); err != ErrChanged {
		t.Fatalf("stale: %v", err)
	}
	if data, _, err := c.Read(ctx); err != nil || string(data) != "rules" {
		t.Fatalf("rules changed: %q, %v", data, err)
	}
}

func TestETagAndSize(t *testing.T) {
	for _, tag := range []string{"", "*", "1", `W/"v1"`, `"a","b"`, `"bad value"`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" {
				t.Error("write with invalid ETag")
			}
			w.Header().Set("ETag", tag)
		}))
		c := Config{Address: server.URL}
		if _, _, err := c.Read(t.Context()); err != errETag {
			t.Errorf("read tag %q: %v", tag, err)
		}
		if tag != "" && c.Write(t.Context(), []byte("value"), tag) != errETag {
			t.Errorf("accepted invalid tag %q", tag)
		}
		server.Close()
	}
	huge := bytes.Repeat([]byte("x"), maxSize+1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Write(huge)
	}))
	defer server.Close()
	c := Config{Address: server.URL}
	if _, _, err := c.Read(t.Context()); err != errSize || c.Write(t.Context(), huge, "") != errSize {
		t.Errorf("accepted oversized file: %v", err)
	}
}
