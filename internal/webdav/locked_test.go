package webdav

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

// 模拟网盘忽略 PUT 的写入条件, 同一秒内同大小的文件共用 302 响应中的 ETag.
func moveServer(t *testing.T, mode string, beforePut func(string)) (Config, func() map[string]string) {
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
		case "MOVE":
			dest, err := url.Parse(r.Header.Get("Destination"))
			if err != nil || dest.Scheme != "http" || dest.Host != r.Host || dest.Path == path || r.Header.Get("Overwrite") != "F" {
				t.Errorf("invalid MOVE headers: %v", r.Header)
				w.WriteHeader(400)
				return
			}
			if _, exists := files[dest.Path]; mode == "blocked" || exists && mode != "overwrite" {
				w.WriteHeader(500)
				return
			}
			files[dest.Path] = data
			delete(files, path)
			if mode == "delayed" {
				stalePath, staleData = path, data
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

func TestProbeMove(t *testing.T) {
	for _, mode := range []string{"exclusive", "delayed", "overwrite", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			c, files := moveServer(t, mode, nil)
			useMove, err := c.Probe(t.Context())
			want := mode == "exclusive" || mode == "delayed"
			if useMove != want || (err == nil) != want {
				t.Errorf("useMove=%v, err=%v", useMove, err)
			}
			if left := files(); len(left) != 0 {
				t.Errorf("probe files left: %v", left)
			}
		})
	}
}

func TestLockedWrites(t *testing.T) {
	const a, b = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ctx := t.Context()
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	c, files := moveServer(t, "exclusive", func(data string) {
		if data == "new" {
			close(started)
			<-resume
		}
	})
	cleanup := func(owner string) {
		t.Helper()
		if err := c.CleanupWrite(ctx, Hosts, owner); err != nil {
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
	go func() { done <- c.WriteLocked(ctx, Hosts, a, []byte("new"), version) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first writer stopped before PUT: %v", err)
	}
	held := files()
	if err := c.WriteLocked(ctx, Hosts, b, []byte("bad"), version); err == nil {
		t.Fatal("second writer acquired an occupied lock")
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
	if err := c.WriteLocked(ctx, Hosts, b, []byte("bad"), version); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale write: %v", err)
	}
	cleanup(b)
	data, next, err := c.ReadLocked(ctx, Hosts)
	if err != nil || string(data) != "new" || next == version || len(files()) != 1 {
		t.Fatal(string(data), next, err, files())
	}
}
