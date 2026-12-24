package rulesync

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	mu         sync.Mutex
	files      map[string]string
	offline    bool
	competing  string
	url        string
	lockMethod webdav.LockMethod
	transfers  int
	failUnlock bool
	password   string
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
		if _, pass, _ := r.BasicAuth(); d.password != "" && pass != d.password {
			w.WriteHeader(401)
			return
		}
		if r.Method == "PROPFIND" {
			if d.lockMethod != webdav.LockCopy || r.URL.Path != "/user/" || r.Header.Get("Depth") != "1" {
				t.Errorf("错误的目录请求 %q, Depth %q", r.URL.Path, r.Header.Get("Depth"))
				w.WriteHeader(400)
				return
			}
			d.list(w)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/user/")
		locked := d.lockMethod != ""
		marker := locked && strings.HasPrefix(name, "capybara-")
		files := []string{"tasks.json", "hosts.json", "dns-subscriptions.json", "proxy-outlets.json", "proxy-rules.json"}
		if strings.Contains(name, "/") || !slices.Contains(files, name) && !strings.HasPrefix(name, "capybara-test-") && !marker {
			t.Errorf("错误路径 %q", r.URL.Path)
			w.WriteHeader(403)
			return
		}
		if r.Method == "PUT" && d.competing != "" && (name == "proxy-rules.json" || name == "proxy-outlets.json" || name == "tasks.json") {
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
			if locked && r.URL.RawQuery == "" {
				w.Header().Set("ETag", `"same"`)
				http.Redirect(w, r, r.URL.Path+"?download", 302)
				return
			}
			if !locked {
				w.Header().Set("ETag", tag)
			}
			io.WriteString(w, content)
		case "PUT":
			if !locked && (found && r.Header.Get("If-Match") != tag || !found && r.Header.Get("If-None-Match") != "*") {
				w.WriteHeader(412)
				return
			}
			body, _ := io.ReadAll(r.Body)
			d.files[name] = string(body)
			w.WriteHeader(201)
		case "MOVE", "COPY":
			dest, err := url.Parse(r.Header.Get("Destination"))
			if !locked || !found || err != nil || r.Header.Get("Overwrite") != "F" {
				w.WriteHeader(400)
				return
			}
			target := strings.TrimPrefix(dest.Path, "/user/")
			exclusive := r.Method == string(d.lockMethod)
			if strings.HasPrefix(target, "capybara-lock-") && !exclusive {
				t.Errorf("使用了可覆盖已有目标的 %s 创建写锁", r.Method)
			}
			// COPY 模式下 MOVE 可覆盖已有文件, 只有 COPY 保留源文件并拒绝覆盖.
			if _, exists := d.files[target]; exists && exclusive {
				w.WriteHeader(412)
				return
			}
			d.transfers++
			d.files[target] = content
			if r.Method == "COPY" {
				w.WriteHeader(204)
				return
			}
			delete(d.files, name)
			w.WriteHeader(201)
		case "DELETE":
			if d.failUnlock && (strings.HasPrefix(name, "capybara-lock-") || strings.HasPrefix(name, "capybara-write-")) {
				w.WriteHeader(503)
				return
			}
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

func (d *directory) list(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/user/</D:href></D:response>`)
	for name := range d.files {
		fmt.Fprintf(w, `<D:response><D:href>/user/%s</D:href><D:propstat><D:prop/><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, url.PathEscape(name))
	}
	io.WriteString(w, `</D:multistatus>`)
}

type device struct {
	plans     map[string]openwrt.RuleSyncSchedule
	rules     []proxy.SyncRule
	hosts     []openwrt.Host
	hostError error
	reloads   int
}

func testRuleCommand(hosts bool) string {
	if hosts {
		return "sync-hosts"
	}
	return "sync-rules"
}

func (d *device) schedule(command string) openwrt.RuleSyncSchedule {
	s := d.plans[command]
	if s.Plan.Kind == "" {
		s.Plan = openwrt.SyncPlan{Kind: "daily", Time: "00:00"}
	}
	s.Revision = openwrt.Revision([]any{command, s.Plan, s.Enabled})
	return s
}

func (d *device) RuleSyncEnabled(hosts bool) (bool, error) {
	return d.plans[testRuleCommand(hosts)].Enabled, nil
}
func (d *device) RuleSyncSchedule(_ context.Context, hosts bool) (openwrt.RuleSyncSchedule, error) {
	return d.schedule(testRuleCommand(hosts)), nil
}
func (d *device) SetSyncPlan(_ context.Context, command string, on bool, plan openwrt.SyncPlan, rev string) error {
	if d.schedule(command).Revision != rev {
		return openwrt.ErrRuleSyncChanged
	}
	d.plans[command] = openwrt.RuleSyncSchedule{Enabled: on, Plan: plan}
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
	d := &device{plans: map[string]openwrt.RuleSyncSchedule{}, rules: []proxy.SyncRule{}, hosts: []openwrt.Host{}}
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
