package webdav

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// 模拟网盘忽略 PUT 的写入条件, 同一秒内同大小的文件共用 302 响应中的 ETag.
func lockServer(t *testing.T, mode string, beforePut func(string)) (Config, func() map[string]string) {
	t.Helper()
	var mu sync.Mutex
	files := map[string]string{}
	var stalePath, staleData string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		if r.Method == "PUT" && beforePut != nil {
			beforePut(string(body))
		}
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "PROPFIND" {
			if path != "/dav/" || r.Header.Get("Depth") != "1" || !strings.HasPrefix(mode, "copy") {
				t.Errorf("unexpected PROPFIND %s", path)
			}
			w.WriteHeader(207)
			io.WriteString(w, `<multistatus xmlns="DAV:">`)
			for name := range files {
				if mode != "copy-incomplete" {
					fmt.Fprintf(w, "<response><href>%s</href></response>", name)
				}
			}
			io.WriteString(w, "</multistatus>")
			return
		}
		data, ok := files[path]
		// 模拟已移动的源文件在下载节点仍可短暂读取.
		if r.Method == "GET" && path == stalePath {
			data, ok = staleData, true
			if r.URL.RawQuery != "" {
				stalePath = ""
			}
		}
		if !ok && r.Method != "PUT" {
			w.WriteHeader(404)
			return
		}
		switch r.Method {
		case "PUT":
			files[path] = string(body)
			w.WriteHeader(201)
		case "GET":
			if r.URL.RawQuery == "" {
				w.Header().Set("ETag", fmt.Sprintf(`"1700000000-%d"`, len(data)))
				http.Redirect(w, r, path+"?sign=download", 302)
				return
			}
			io.WriteString(w, data)
		case "MOVE", "COPY":
			dest, err := url.Parse(r.Header.Get("Destination"))
			if err != nil || dest.Scheme != "http" || dest.Host != r.Host || !strings.HasPrefix(dest.Path, "/dav/") || dest.Path == path || r.Header.Get("Overwrite") != "F" {
				t.Errorf("invalid %s headers: %v", r.Method, r.Header)
				w.WriteHeader(400)
				return
			}
			_, exists := files[dest.Path]
			// 实测有服务在 MOVE 时覆盖已有目标并返回 204, 对 COPY 则返回 412.
			copyMode := strings.HasPrefix(mode, "copy")
			if r.Method == "COPY" {
				if !copyMode {
					w.WriteHeader(405)
					return
				}
				if exists && mode != "copy-overwrite" {
					if mode == "copy-false-conflict" {
						files[dest.Path] = data
					}
					w.WriteHeader(412)
					return
				}
				files[dest.Path] = data
				if mode == "copy-lost" {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(204)
				return
			}
			if mode == "copy-only" {
				w.WriteHeader(405)
				return
			}
			if mode == "blocked" || exists && mode != "overwrite" && !copyMode {
				w.WriteHeader(500)
				return
			}
			files[dest.Path] = data
			delete(files, path)
			if mode == "delayed" || copyMode {
				stalePath, staleData = path, data
			}
			if copyMode {
				w.WriteHeader(204)
				return
			}
			w.WriteHeader(201)
		case "DELETE":
			delete(files, path)
			w.WriteHeader(204)
		default:
			w.WriteHeader(405)
		}
	}))
	t.Cleanup(server.Close)
	return Config{Address: server.URL + "/dav/"}, func() map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(files)
	}
}

func TestProbeLock(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want LockMethod
	}{
		{"exclusive", LockMove}, {"delayed", LockMove}, {"overwrite", ""}, {"blocked", ""},
		{"copy", LockCopy}, {"copy-only", LockCopy}, {"copy-overwrite", ""},
		{"copy-false-conflict", ""}, {"copy-lost", ""}, {"copy-incomplete", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			c, files := lockServer(t, tc.mode, nil)
			method, err := c.Probe(t.Context())
			if method != tc.want || (err == nil) != (tc.want != "") {
				t.Errorf("method=%q, err=%v", method, err)
			}
			if left := files(); len(left) != 0 {
				t.Errorf("probe files left: %v", left)
			}
		})
	}
}

func TestLockedWrites(t *testing.T) {
	for _, method := range []LockMethod{LockMove, LockCopy} {
		t.Run(string(method), func(t *testing.T) { testLockedWrites(t, method) })
	}
}

func testLockedWrites(t *testing.T, method LockMethod) {
	const a, b = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ctx := t.Context()
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	c, files := lockServer(t, strings.ToLower(string(method)), func(data string) {
		if data == "new" {
			close(started)
			<-resume
		}
	})
	cleanup := func(owner string) {
		t.Helper()
		if err := c.CleanupWrite(ctx, Hosts, method, owner); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.WriteHosts(ctx, []byte("old"), ""); err != nil {
		t.Fatal(err)
	}
	data, version, err := c.ReadLocked(ctx, Hosts)
	if err != nil || string(data) != "old" || version == "" {
		t.Fatal(string(data), version, err)
	}
	// A 持锁且尚未写入时, B 读到同一个版本, 只能清理自己的临时标记.
	done := make(chan error, 1)
	go func() { done <- c.WriteLocked(ctx, Hosts, method, a, []byte("new"), version) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first writer stopped before PUT: %v", err)
	}
	held := files()
	if err := c.WriteLocked(ctx, Hosts, method, b, []byte("bad"), version); !errors.Is(err, errWriteLock) {
		t.Fatalf("second writer: %v", err)
	}
	cleanup(b)
	if len(held) < 2 || !maps.Equal(held, files()) {
		t.Fatalf("foreign cleanup changed files: %v -> %v", held, files())
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	cleanup(a)
	cleanup(a)

	// 文件大小和 ETag 相同, 过期版本仍应被拒绝.
	if err := c.WriteLocked(ctx, Hosts, method, b, []byte("bad"), version); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale write: %v", err)
	}
	cleanup(b)
	data, next, err := c.ReadLocked(ctx, Hosts)
	if err != nil || string(data) != "new" || next == version || len(files()) != 1 {
		t.Fatal(string(data), next, err, files())
	}
}
