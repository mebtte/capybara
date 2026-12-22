package rulesync

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

// 模拟真正的 HTTP 条件写入. 文件与临时探测都必须直接位于填写的目录下.
type directory struct {
	mu        sync.Mutex
	files     map[string]string
	offline   bool
	competing string
	url       string
}

func newDirectory(t *testing.T) *directory {
	d := &directory{files: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.offline {
			w.WriteHeader(503)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/user/")
		if strings.Contains(name, "/") || name != "hosts.json" && name != "proxy-rules.json" && !strings.HasPrefix(name, "capybara-test-") {
			t.Errorf("错误路径 %q", r.URL.Path)
			w.WriteHeader(403)
			return
		}
		if r.Method == "PUT" && d.competing != "" && name == "proxy-rules.json" {
			d.files[name], d.competing = d.competing, ""
		}
		content, found := d.files[name]
		tag := fmt.Sprintf("%q", openwrt.Revision(content))
		switch r.Method {
		case "GET":
			if !found {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("ETag", tag)
			io.WriteString(w, content)
		case "PUT":
			if found && r.Header.Get("If-Match") != tag || !found && r.Header.Get("If-None-Match") != "*" {
				w.WriteHeader(412)
				return
			}
			body, _ := io.ReadAll(r.Body)
			d.files[name] = string(body)
			w.WriteHeader(201)
		case "DELETE":
			delete(d.files, name)
			w.WriteHeader(204)
		default:
			t.Error(r.Method)
			w.WriteHeader(405)
		}
	}))
	t.Cleanup(server.Close)
	d.url = server.URL + "/user/"
	return d
}

type device struct {
	on        map[bool]bool
	rules     []proxy.SyncRule
	hosts     []openwrt.Host
	hostError error
	reloads   int
}

func (d *device) RuleSyncEnabled(hosts bool) (bool, error) { return d.on[hosts], nil }
func (d *device) RuleSyncSchedule(_ context.Context, hosts bool) (openwrt.RuleSyncSchedule, error) {
	return openwrt.RuleSyncSchedule{Revision: openwrt.Revision(d.on[hosts]), Enabled: d.on[hosts]}, nil
}
func (d *device) SetRuleSyncSchedule(_ context.Context, hosts, on bool, rev string) error {
	if openwrt.Revision(d.on[hosts]) != rev {
		return openwrt.ErrRuleSyncChanged
	}
	d.on[hosts] = on
	return nil
}
func (d *device) RecoverRuleSyncSchedule(context.Context) error { return nil }
func (d *device) ReadRules() ([]proxy.SyncRule, error)          { return slices.Clone(d.rules), nil }
func (d *device) ApplyRules(_ context.Context, rev string, next []proxy.SyncRule) error {
	if openwrt.Revision(d.rules) != rev {
		return proxy.ErrChanged
	}
	d.rules = next
	return nil
}
func (d *device) Hosts(context.Context) ([]openwrt.Host, error) { return slices.Clone(d.hosts), nil }
func (d *device) SetHosts(_ context.Context, rev string, next []openwrt.Host) error {
	if d.hostError != nil {
		return d.hostError
	}
	if !slices.Equal(d.hosts, next) && openwrt.HostsRevision(d.hosts) != rev {
		return openwrt.ErrHostsChanged
	}
	d.hosts = next
	d.reloads++
	return nil
}

func (dir *directory) connect(t *testing.T) (*Manager, *device) {
	t.Helper()
	d := &device{on: map[bool]bool{}, rules: []proxy.SyncRule{}, hosts: []openwrt.Host{}}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, layout.DataLink), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(root, d, d)
	s, err := m.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Configure(t.Context(), "save", s.Revision, webdav.Config{Address: dir.url}); err != nil {
		t.Fatal(err)
	}
	return m, d
}

func status(t *testing.T, j Job) Status {
	t.Helper()
	s, err := j.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func run(t *testing.T, j Job, action string) Status {
	t.Helper()
	s := status(t, j)
	f, err := j.Start(t.Context(), Command{Action: action, Revision: s.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if f != nil {
		if err := f(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return status(t, j)
}
