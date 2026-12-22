package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

// 临时目录替身仅保存测试请求, 让接口、异步任务和连接测试都使用同一份配置.
type davSite struct {
	url    string
	files  sync.Map
	probes atomic.Int32
}

func newDavSite(t *testing.T, beforePut func(string)) *davSite {
	t.Helper()
	s := &davSite{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		path := r.URL.Path
		// 模拟网盘把 GET 转到签名下载链接, PUT 和 DELETE 仍使用 WebDAV 目录.
		if file, ok := strings.CutPrefix(path, "/download/"); ok {
			if r.Method != "GET" || r.URL.RawQuery != "sign=a%2Fb%3D" {
				w.WriteHeader(403)
				return
			}
			path = "/cloud/" + file
		} else if user != "admin" || pass != davSecret {
			w.WriteHeader(401)
			return
		} else if file, ok := strings.CutPrefix(path, "/cloud/"); ok && r.Method == "GET" {
			http.Redirect(w, r, "/download/"+file+"?sign=a%2Fb%3D", http.StatusFound)
			return
		}
		current, exists := s.files.Load(path)
		tag := `"` + openwrt.Revision(current) + `"`
		switch r.Method {
		case "GET":
			if !exists {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("ETag", tag)
			io.WriteString(w, current.(string))
		case "PUT":
			if r.Header.Get("If-None-Match") == "*" && exists || r.Header.Get("If-Match") != "" && r.Header.Get("If-Match") != tag {
				w.WriteHeader(412)
				return
			}
			if beforePut != nil {
				beforePut(path)
			}
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(400)
				return
			}
			s.files.Store(path, string(raw))
			w.WriteHeader(201)
		case "DELETE":
			s.files.Delete(path)
			s.probes.Add(1)
			w.WriteHeader(204)
		default:
			w.WriteHeader(405)
		}
	}))
	t.Cleanup(server.Close)
	s.url = server.URL
	return s
}

func (s *davSite) check(t *testing.T, path, content string) {
	t.Helper()
	raw, ok := s.files.Load(path)
	if !ok || !strings.Contains(raw.(string), content) || strings.Contains(raw.(string), davSecret) {
		t.Fatal(path, raw)
	}
}

func (f davAPI) addRule(t *testing.T, name string) {
	t.Helper()
	rows, _ := f.device.ReadRules()
	body := fmt.Sprintf(`{"action":"rule","revision":%q,"mode":"direct","value":%q}`, openwrt.Revision(rows), name)
	f.send(t, proxyPath, body, 200, nil)
}

func TestWebDAVSettings(t *testing.T) {
	site := newDavSite(t, nil)
	f := newDavAPI(t)
	initial := f.settings(t, "")
	url := site.url + "/dav"
	if test := f.settings(t, davConfig("test", initial.Revision, url, "admin", davSecret)); test != initial || site.probes.Load() != 1 {
		t.Fatal(test)
	}
	if saved := f.settings(t, ""); saved != initial {
		t.Fatal("test saved credentials", saved)
	}
	save := davConfig("save", initial.Revision, url, "admin", davSecret)
	saved := f.settings(t, save)
	if !saved.HasPassword || saved.Username != "admin" || saved.Address != url+"/" || saved.Revision == initial.Revision {
		t.Fatal(saved)
	}
	f.send(t, webdavPath, save, 412, nil)
	f.send(t, webdavPath, davConfig("test", initial.Revision, url, "admin", davSecret), 412, nil)
	if got := f.settings(t, davConfig("test", saved.Revision, saved.Address, "admin", "")); got != saved || site.probes.Load() != 2 {
		t.Fatal("credential reuse", got)
	}
	// 同一主机下另一个目录也需要重新填写密码.
	f.send(t, webdavPath, davConfig("test", saved.Revision, site.url+"/other", "admin", ""), 400, nil)
	if got := f.settings(t, ""); got != saved || site.probes.Load() != 2 {
		t.Fatal(got)
	}
	cleared := f.settings(t, davConfig("clear", saved.Revision, "", "", ""))
	if cleared.HasPassword || cleared.Address != "" || cleared.Username != "" || cleared.Revision == saved.Revision {
		t.Fatal(cleared)
	}
}

func TestWebDAVSignedDownload(t *testing.T) {
	site := newDavSite(t, nil)
	f := newDavAPI(t)
	initial := f.settings(t, "")
	url := site.url + "/cloud/"
	if got := f.settings(t, davConfig("test", initial.Revision, url, "admin", davSecret)); got != initial || site.probes.Load() != 1 {
		t.Fatal(got)
	}
	f.settings(t, davConfig("save", initial.Revision, url, "admin", davSecret))
	const path = "/cloud/proxy-rules.json"
	site.files.Store(path, `{"version":1,"rules":[{"id":"abcd1234","value":"remote.example","mode":"direct"}]}`)
	f.addRule(t, "local.example")
	off := f.status(t, rulesSyncPath, "")
	f.status(t, rulesSyncPath, davCommand("enable", off.Revision))
	f.h.davTasks.wg.Wait()
	if on := f.status(t, rulesSyncPath, ""); on.Error != "" || on.LastAt == 0 || site.probes.Load() != 2 {
		t.Fatal(on)
	}
	site.check(t, path, "remote.example")
	site.check(t, path, "local.example")
}

func TestWebDAVSyncAfterSave(t *testing.T) {
	// 第一轮上传尚未完成时修改本地规则, 验证任务合并和完成后的再次同步.
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	pause := sync.OnceFunc(func() { close(started); <-resume })
	site := newDavSite(t, func(path string) {
		if path == "/dav/proxy-rules.json" {
			pause()
		}
	})
	f := newDavAPI(t)
	t.Cleanup(release)
	saved := f.settings(t, davConfig("save", f.settings(t, "").Revision, site.url+"/dav", "admin", davSecret))
	off := f.status(t, rulesSyncPath, "")
	running := f.status(t, rulesSyncPath, davCommand("enable", off.Revision))
	if !running.Enabled || !running.Configured || !running.Running {
		t.Fatal(running)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("initial upload not started")
	}
	f.send(t, rulesSyncPath, davCommand("sync", running.Revision), 423, nil)
	f.addRule(t, "first.example")
	release()
	f.h.davTasks.wg.Wait()
	site.check(t, "/dav/proxy-rules.json", "first.example")
	on := f.status(t, rulesSyncPath, "")
	if on.Running || on.LastAt == 0 || on.Error != "" || !on.Enabled {
		t.Fatal(on)
	}
	f.send(t, rulesSyncPath, davCommand("disable", off.Revision), 412, nil)
	f.addRule(t, "second.example")
	f.h.davTasks.wg.Wait()
	site.check(t, "/dav/proxy-rules.json", "second.example")
	hosts := f.status(t, hostsSyncPath, "")
	if hosts.Enabled {
		t.Fatal(hosts)
	}
	f.status(t, hostsSyncPath, davCommand("enable", hosts.Revision))
	f.h.davTasks.wg.Wait()
	w := settingRequest(f.h, f.cookie, hostsPath, "PUT", hostsBody, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	f.h.davTasks.wg.Wait()
	site.check(t, "/dav/hosts.json", "router.lan")
	f.send(t, webdavPath, davConfig("clear", saved.Revision, "", "", ""), 400, nil)
	// 更换目录后两个开关独立执行首次合并, 原目录保留已有文件.
	saved = f.settings(t, davConfig("save", saved.Revision, site.url+"/other", "admin", davSecret))
	f.h.davTasks.wg.Wait()
	site.check(t, "/other/hosts.json", "router.lan")
	site.check(t, "/other/proxy-rules.json", "second.example")
	for _, path := range []string{hostsSyncPath, rulesSyncPath} {
		state := f.status(t, path, "")
		if !state.Enabled || state.Running || state.Error != "" || state.LastAt == 0 {
			t.Fatal(state)
		}
		if result := f.status(t, path, davCommand("disable", state.Revision)); result.Enabled || result.Running {
			t.Fatal(result)
		}
	}
	f.addRule(t, "local.example")
	f.h.davTasks.wg.Wait()
	if raw, _ := site.files.Load("/other/proxy-rules.json"); strings.Contains(raw.(string), "local.example") {
		t.Fatal("disabled job uploaded edits")
	}
	f.settings(t, davConfig("clear", saved.Revision, "", "", ""))
}
