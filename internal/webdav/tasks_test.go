package webdav

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTaskBackupSize(t *testing.T) {
	checkLargeFile(t, Tasks, "/tasks.json")
}

func TestOutletFileSize(t *testing.T) {
	checkLargeFile(t, ProxyOutlets, "/proxy-outlets.json")
}

func checkLargeFile(t *testing.T, resource Resource, path string) {
	t.Helper()
	ctx := t.Context()
	file := new(testFile)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			t.Error(r.URL.Path)
			w.WriteHeader(400)
			return
		}
		file.serve(w, r)
	}))
	defer srv.Close()
	cfg := Config{Address: srv.URL}
	input := bytes.Repeat([]byte("a"), maxSize+1)
	if err := cfg.WriteResource(ctx, resource, input, ""); err != nil {
		t.Fatal(err)
	}
	got, tag, err := cfg.ReadResource(ctx, resource)
	if err != nil || !bytes.Equal(got, input) {
		t.Fatal(err, len(got))
	}
	huge := make([]byte, (4<<20)+1)
	if err := cfg.WriteResource(ctx, resource, huge, tag); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal(err)
	}
	if err := cfg.WriteLocked(ctx, resource, LockMove, strings.Repeat("a", 32), huge, ""); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal(err)
	}
	file.mu.Lock()
	file.data = huge
	file.mu.Unlock()
	if _, _, err := cfg.ReadResource(ctx, resource); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal(err)
	}
}

func TestTaskBackupRetryRedirect(t *testing.T) {
	for _, code := range []int{404, 429, 503} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/tasks.json" {
				http.Redirect(w, r, "/download?private=true", 302)
				return
			}
			w.WriteHeader(code)
		}))
		_, _, err := (Config{Address: srv.URL}).ReadResource(t.Context(), Tasks)
		srv.Close()
		if err == nil || err == ErrMissing || Retryable(err) != (code != 404) || strings.Contains(err.Error(), "private") {
			t.Fatal(code, err)
		}
	}
}
