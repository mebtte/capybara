package webdav

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestProbe(t *testing.T) {
	for _, scenario := range []string{"ok", "If-Match", "If-None-Match", "weak", "cancel", "lost", "no-delete", "occupied"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			file := &testFile{ignore: scenario}
			if scenario == "occupied" {
				file.data = []byte("existing")
			}
			var mu sync.Mutex
			var path string
			deletes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if path == "" {
					path = r.URL.Path
				}
				if !strings.HasPrefix(path, "/capybara-test-") || strings.Count(path, "/") != 1 ||
					r.URL.Path != path || r.Header.Get("Authorization") != "" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				switch r.Method {
				case "GET":
					if scenario == "cancel" {
						cancel()
						return
					}
					if scenario == "weak" {
						w.Header().Set("ETag", `W/"weak"`)
						return
					}
				case "DELETE":
					deletes++
					path = ""
					if scenario == "no-delete" {
						w.WriteHeader(403)
						return
					}
				}
				file.serve(w, r)
				if scenario == "lost" && r.Method == "PUT" {
					panic(http.ErrAbortHandler)
				}
			}))
			err := (Config{Address: server.URL}).Test(ctx)
			server.Close()
			mu.Lock()
			defer mu.Unlock()
			if scenario == "occupied" {
				if err != ErrChanged || deletes != 0 || string(file.data) != "existing" {
					t.Fatalf("modified another file: %q, %v", file.data, err)
				}
				return
			}
			wantDeletes := 1
			if scenario == "If-Match" || scenario == "If-None-Match" {
				wantDeletes++ // MOVE 不可用时, COPY 使用另一份测试文件.
			}
			if deletes != wantDeletes || (scenario != "no-delete" && file.data != nil) {
				t.Fatalf("deleted %d times, contents %q", deletes, file.data)
			}
			switch scenario {
			case "ok":
				if err != nil || file.rev != 2 {
					t.Errorf("expected two successful writes: %d, %v", file.rev, err)
				}
			case "If-Match", "If-None-Match":
				if !errors.Is(err, errConditions) {
					t.Errorf("missing precondition check: %v", err)
				}
			default:
				if err == nil {
					t.Error("expected probe failure")
				}
			}
		})
	}
}
