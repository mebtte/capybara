package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

type proxyFixture struct {
	usage       proxy.TrafficSnapshot
	usageErr    error
	updateProxy func(context.Context, string) (*url.URL, error)
	devices     []proxy.Device
	devicesErr  error
	action      func(proxy.Command, io.Reader, func(proxy.Progress)) error
	size        int64
	pending     bool
	failures    []error
}

func (f *proxyFixture) ProgramUpdateProxy(ctx context.Context, target string) (*url.URL, error) {
	if f.updateProxy != nil {
		return f.updateProxy(ctx, target)
	}
	return nil, nil
}

func (f *proxyFixture) Traffic(context.Context) (proxy.TrafficSnapshot, error) {
	return f.usage, f.usageErr
}

func (f *proxyFixture) State(context.Context) (proxy.State, error) {
	return proxy.State{Service: proxy.Service{Revision: openwrt.Revision("proxy")}}, nil
}
func (f *proxyFixture) Devices() ([]proxy.Device, error) { return f.devices, f.devicesErr }
func (f *proxyFixture) UploadSize(revision string) (int64, error) {
	return f.size, f.Check(proxy.Command{Action: "upload", Revision: revision})
}
func (f *proxyFixture) Check(q proxy.Command) error {
	if q.Revision != openwrt.Revision("proxy") {
		return proxy.ErrChanged
	}
	return nil
}
func (f *proxyFixture) Execute(_ context.Context, q proxy.Command, r io.Reader, report func(proxy.Progress)) error {
	return f.action(q, r, report)
}
func (f *proxyFixture) Recover(context.Context) error {
	if len(f.failures) > 0 {
		err := f.failures[0]
		f.failures = f.failures[1:]
		return err
	}
	f.pending = false
	return nil
}
func (f *proxyFixture) Pending() bool { return f.pending }

func TestProxyAuthorizationAndInput(t *testing.T) {
	h, _, c := newCleanupAPI(t)
	rev := openwrt.Revision("proxy")
	upload := proxyPath + "/upload?revision=" + rev
	body := `{"action":"install","revision":"` + rev + `"}`
	h.proxy = &proxyFixture{size: proxy.UploadSize, action: func(proxy.Command, io.Reader, func(proxy.Progress)) error {
		t.Error("意外执行代理操作")
		return proxy.ErrInvalid
	}}
	file := func(header http.Header) {
		archiveHeaders(header)
		header.Set("Content-Type", "application/octet-stream")
	}
	for _, tc := range []struct {
		path, method, body string
		cookie             *http.Cookie
		headers            func(http.Header)
		want               int
	}{
		{proxyPath, "GET", "", nil, nil, 401},
		{proxyPath, "POST", body, nil, archiveHeaders, 401},
		{proxyPath, "POST", body, c, nil, 403},
		{proxyPath, "POST", body, c, func(h http.Header) { archiveHeaders(h); h.Set("Origin", "https://other.invalid") }, 403},
		{proxyPath, "POST", body, c, file, 415},
		{proxyPath, "POST", `{"action":"install","revision":""}`, c, archiveHeaders, 412},
		{proxyPath, "POST", `{"action":"install","revision":"","url":"https://other.invalid"}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"install","revision":null}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"install","action":"stop","revision":""}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"check-update","revision":"` + rev + `"}`, nil, archiveHeaders, 401},
		{proxyPath, "POST", `{"action":"check-update","revision":"","url":"https://other.invalid"}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"update","revision":"` + rev + `"}`, c, nil, 403},
		{proxyPath, "POST", `{"action":"update","revision":"","version":"v1.0.0"}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"update","revision":"` + openwrt.Revision("old") + `"}`, c, archiveHeaders, 412},
		{proxyPath, "POST", `{"action":"device","mac":"aa","revision":"","mode":"global","node":"one"}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"rule-update-target","revision":"","target":""}`, nil, archiveHeaders, 401},
		{proxyPath, "POST", `{"action":"rule-update-target","revision":"","target":""}`, c, nil, 403},
		{proxyPath, "POST", `{"action":"rule-update-target","revision":""}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"rule-update-target","revision":"","target":null}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"rule-update-target","revision":"","target":"","url":"https://example.org"}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"refresh-rules","revision":"","target":"s1"}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"group","name":"test","revision":"","strategy":"fallback","members":[{"subscription":"s","node":"one","node":"two"}]}`, c, archiveHeaders, 400},
		{proxyPath, "POST", `{"action":"upload","revision":""}`, c, archiveHeaders, 400},
		{upload, "GET", "", c, nil, 405},
		{upload, "POST", "", nil, file, 401},
		{upload, "POST", "", c, nil, 403},
		{upload, "POST", "", c, archiveHeaders, 415},
		{upload, "POST", "short", c, file, 400},
		{proxyPath + "/upload?revision=" + openwrt.Revision("old"), "POST", "short", c, file, 412},
		{upload + "&revision=" + rev, "POST", "", c, file, 400},
	} {
		if w := settingRequest(h, tc.cookie, tc.path, tc.method, tc.body, tc.headers); w.Code != tc.want {
			t.Errorf("%s %s %s got %d, want %d", tc.method, tc.path, tc.body, w.Code, tc.want)
		}
	}
}

func TestProxyGroupMembers(t *testing.T) {
	h, _, c := newCleanupAPI(t)
	var saved [][]proxy.Member
	h.proxy = &proxyFixture{action: func(q proxy.Command, _ io.Reader, _ func(proxy.Progress)) error {
		saved = append(saved, q.Members)
		return nil
	}}
	send := func(members string, want int) {
		t.Helper()
		body := `{"action":"group","name":"test","revision":"","strategy":"fallback","members":[` + members + `]}`
		if w := settingRequest(h, c, proxyPath, "POST", body, archiveHeaders); w.Code != want {
			t.Fatal(body, w.Code)
		}
	}
	send(`{"subscription":"s1","all":true},{"subscription":"s2","node":"HK"}`, 200)
	for _, fields := range []string{
		``, `,"all":false`, `,"all":null`, `,"all":"true"`, `,"all":true,"all":true`,
		`,"node":null`, `,"node":""`, `,"all":true,"node":""`, `,"all":true,"node":"HK"`, `,"all":false,"node":"HK"`,
	} {
		send(`{"subscription":"s1"`+fields+`}`, 400)
	}
	if !reflect.DeepEqual(saved, [][]proxy.Member{{{Subscription: "s1", All: true}, {Subscription: "s2", Node: "HK"}}}) {
		t.Fatal(saved)
	}
}

func TestProxySubscriptionUpdateHours(t *testing.T) {
	h, _, c := newCleanupAPI(t)
	var got []int
	h.proxy = &proxyFixture{action: func(q proxy.Command, _ io.Reader, _ func(proxy.Progress)) error {
		if q.UpdateHours == nil || q.AutoUpdate != nil {
			t.Fatal(q)
		}
		got = append(got, *q.UpdateHours)
		return nil
	}}
	for _, tc := range []struct {
		input  string
		status int
	}{{"0", 200}, {"1", 200}, {"12", 200}, {"24", 200}, {"null", 400}, {"true", 400}, {`"1"`, 400}, {"1.5", 400}, {`12,"updateHours":24`, 400}} {
		body := `{"action":"subscription","revision":"","name":"订阅","url":"https://example.org/sub","updateHours":` + tc.input + `}`
		if w := settingRequest(h, c, proxyPath, "POST", body, archiveHeaders); w.Code != tc.status {
			t.Fatal(tc, w.Code)
		}
	}
	if len(got) != 4 || got[0] != 0 || got[1] != 1 || got[2] != 12 || got[3] != 24 {
		t.Fatal(got)
	}
}

func TestProxyRuleUpdateTarget(t *testing.T) {
	h, _, c := newCleanupAPI(t)
	rev := openwrt.Revision("proxy")
	var targets []string
	h.proxy = &proxyFixture{action: func(q proxy.Command, _ io.Reader, progress func(proxy.Progress)) error {
		if q.Action != "rule-update-target" || progress != nil {
			t.Error("应同步保存更新出口", q)
		}
		if q.Revision != rev {
			return proxy.ErrChanged
		}
		targets = append(targets, q.Target)
		return nil
	}}
	for _, tc := range []struct {
		revision, target string
		status           int
	}{{rev, "s1", 200}, {openwrt.Revision("old"), "", 412}, {rev, "", 200}} {
		body := `{"action":"rule-update-target","revision":"` + tc.revision + `","target":"` + tc.target + `"}`
		if w := settingRequest(h, c, proxyPath, "POST", body, archiveHeaders); w.Code != tc.status {
			t.Fatal(w.Code, w.Body)
		}
	}
	if len(targets) != 2 || targets[0] != "s1" || targets[1] != "" {
		t.Fatal(targets)
	}
}

func TestProxySingleRule(t *testing.T) {
	h, _, c := newCleanupAPI(t)
	rev := openwrt.Revision("proxy")
	add := `{"action":"rule","revision":"` + rev + `","mode":"direct","value":"example.org"}`
	original := `"original":{"mode":"direct","value":"example.org"}`
	edit := `{"action":"rule","revision":"` + rev + `","mode":"proxy","value":"203.0.113.0/24",` + original + `}`
	remove := `{"action":"delete-rule","revision":"` + rev + `",` + original + `}`
	annotated := `"original":{"mode":"direct","value":"example.org","remark":"办公"}`
	addRemark := `{"action":"rule","revision":"` + rev + `","mode":"direct","value":"example.org","remark":"办公"}`
	keepRemark := strings.Replace(edit, original, annotated, 1)
	clearRemark := `{"action":"rule","revision":"` + rev + `","mode":"direct","value":"example.org","remark":"",` + annotated + `}`
	removeAnnotated := strings.Replace(remove, original, annotated, 1)
	var saved []proxy.Command
	h.proxy = &proxyFixture{action: func(q proxy.Command, _ io.Reader, report func(proxy.Progress)) error {
		if report != nil {
			t.Error("单条规则应同步保存")
		}
		if q.Revision != rev {
			return proxy.ErrChanged
		}
		saved = append(saved, q)
		return nil
	}}
	for _, body := range []string{add, edit, remove, addRemark, keepRemark, clearRemark, removeAnnotated} {
		if w := settingRequest(h, nil, proxyPath, "POST", body, archiveHeaders); w.Code != 401 {
			t.Fatal(body, w.Code)
		}
		if w := settingRequest(h, c, proxyPath, "POST", body, nil); w.Code != 403 {
			t.Fatal(body, w.Code)
		}
		old := strings.Replace(body, rev, openwrt.Revision("old"), 1)
		if w := settingRequest(h, c, proxyPath, "POST", old, archiveHeaders); w.Code != 412 {
			t.Fatal(body, w.Code)
		}
		if w := settingRequest(h, c, proxyPath, "POST", body, archiveHeaders); w.Code != 200 {
			t.Fatal(body, w.Code, w.Body)
		}
	}
	before := &proxy.RuleEntry{Mode: "direct", Value: "example.org"}
	remark, empty := "办公", ""
	withRemark := &proxy.RuleEntry{Mode: "direct", Value: "example.org", Remark: remark}
	want := []proxy.Command{
		{Action: "rule", Revision: rev, Mode: "direct", Value: "example.org"},
		{Action: "rule", Revision: rev, Mode: "proxy", Value: "203.0.113.0/24", Original: before},
		{Action: "delete-rule", Revision: rev, Original: before},
		{Action: "rule", Revision: rev, Mode: "direct", Value: "example.org", Remark: &remark},
		{Action: "rule", Revision: rev, Mode: "proxy", Value: "203.0.113.0/24", Original: withRemark},
		{Action: "rule", Revision: rev, Mode: "direct", Value: "example.org", Remark: &empty, Original: withRemark},
		{Action: "delete-rule", Revision: rev, Original: withRemark},
	}
	if !reflect.DeepEqual(saved, want) {
		t.Fatal(saved)
	}
}

func TestProxySingleRuleInput(t *testing.T) {
	h, _, c := newCleanupAPI(t)
	h.proxy = &proxyFixture{action: func(proxy.Command, io.Reader, func(proxy.Progress)) error {
		t.Error("无效规则请求进入保存流程")
		return proxy.ErrInvalid
	}}
	rev := `"revision":"` + openwrt.Revision("proxy") + `"`
	rule := `"mode":"direct","value":"example.org"`
	edit := `{"action":"rule",` + rev + `,`
	remove := `{"action":"delete-rule",` + rev
	for _, body := range []string{
		`{"action":"rule",` + rule + `}`,
		`{"action":"rule","revision":"",` + rule + `}`,
		edit + `"value":"example.org"}`, edit + `"mode":"direct"}`,
		edit + `"mode":"global","value":"example.org"}`, edit + `"mode":"proxy","value":null}`,
		edit + rule + `,"value":"example.net"}`, edit + rule + `,"original":null}`,
		edit + rule + `,"remark":null}`, edit + rule + `,"remark":false}`,
		edit + rule + `,"remark":"a","remark":"b"}`,
		edit + rule + `,"original":{` + rule + `,"remark":null}}`,
		edit + rule + `,"original":{` + rule + `},"original":{` + rule + `}}`,
		remove + `}`, remove + `,"original":null}`, remove + `,"original":{` + rule + `},` + rule + `}`,
		remove + `,"original":{` + rule + `},"remark":"a"}`,
		remove + `,"original":{` + rule + `,"remark":1}}`,
		remove + `,"original":{` + rule + `,"remark":"a","remark":"b"}}`,
		remove + `,"original":{"mode":"direct"}}`, remove + `,"original":{"mode":null,"value":"x"}}`,
		remove + `,"original":{"mode":"proxy","value":" "}}`,
		remove + `,"original":{` + rule + `,"mode":"proxy"}}`, remove + `,"original":{` + rule + `,"id":1}}`,
	} {
		if w := settingRequest(h, c, proxyPath, "POST", body, archiveHeaders); w.Code != 400 {
			t.Errorf("%s got %d", body, w.Code)
		}
	}
}

func TestProxyTaskRetry(t *testing.T) {
	for _, action := range []string{"install", "update"} {
		t.Run(action, func(t *testing.T) { testProxyTaskRetry(t, action) })
	}
}

func testProxyTaskRetry(t *testing.T, action string) {
	synctest.Test(t, func(t *testing.T) {
		h, _, c := newCleanupAPI(t)
		resume := make(chan struct{})
		tries := 0
		h.proxy = &proxyFixture{action: func(q proxy.Command, r io.Reader, report func(proxy.Progress)) error {
			tries++
			if q.Action != action || r != nil {
				t.Error(q)
			}
			if tries == 1 {
				n := int64(1234)
				report(proxy.Progress{Message: "正在下载", Downloaded: &n})
				<-resume
				return proxy.ErrPackage
			}
			report(proxy.Progress{Message: "正在下载", Downloaded: new(int64)})
			<-resume
			report(proxy.Progress{Message: "正在检查系统组件"})
			<-resume
			return nil
		}}
		send := func(want int) {
			t.Helper()
			w := settingRequest(h, c, proxyPath, "POST", `{"action":"`+action+`","revision":"`+openwrt.Revision("proxy")+`"}`, archiveHeaders)
			if w.Code != want {
				t.Errorf("got %d want %d", w.Code, want)
			}
		}
		observe := func(want string) proxy.Task {
			t.Helper()
			synctest.Wait()
			w := settingRequest(h, c, proxyPath, "GET", "", nil)
			var s proxy.State
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil || s.Task.State != want || s.Task.Action != action {
				t.Error(w.Code, w.Body)
			}
			return s.Task
		}
		send(202)
		if task := observe("running"); task.Progress != "正在下载" || task.Downloaded == nil || *task.Downloaded != 1234 {
			t.Error(task)
		}
		send(423)
		if h.packages.TryLock() {
			h.packages.Unlock()
			t.Error("重复安装进入软件包写锁")
		}
		resume <- struct{}{}
		if task := observe("failed"); !strings.Contains(task.Reason, "校验") || task.Downloaded != nil {
			t.Error(task)
		}
		send(202)
		if task := observe("running"); task.Downloaded == nil || *task.Downloaded != 0 {
			t.Error(task)
		}
		resume <- struct{}{}
		if task := observe("running"); task.Progress != "正在检查系统组件" || task.Downloaded != nil {
			t.Error(task)
		}
		close(resume)
		if task := observe("success"); task.Downloaded != nil {
			t.Error(task)
		}
		if tries != 2 {
			t.Fatal(tries)
		}
	})
}

func TestProxyRecoveryReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, c := newCleanupAPI(t)
		f := &proxyFixture{pending: true, failures: []error{proxy.ErrConflict, context.DeadlineExceeded}}
		h.proxy = f
		h.AdoptSystemConfig(t.Context())
		blocked := readRecovery(t, h, c)
		if len(blocked.Tasks) != 1 || blocked.Tasks[0] != (recoveryTask{ID: "proxy", State: "blocked"}) {
			t.Fatal(blocked)
		}
		w := settingRequest(h, c, recoveryPath, "POST", `{"id":"proxy","expected":"`+blocked.Revision+`"}`, archiveHeaders)
		if w.Code != 202 {
			t.Fatal(w.Code, w.Body)
		}
		synctest.Wait()
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0].State != "waiting" {
			t.Fatal(tasks)
		}
		time.Sleep(initialRetry)
		synctest.Wait()
		if f.pending || len(readRecovery(t, h, c).Tasks) != 0 {
			t.Fatal("重试未完成")
		}
	})
}

func TestForgetDeviceProxyConflict(t *testing.T) {
	h, r, c := newCleanupAPI(t)
	device := listDevices(t, h, c)[0]
	// 确认时代理目录发生冲突, 保留设备配置, 待目录恢复后再次确认.
	f := h.proxy.(*proxyFixture)
	f.devicesErr = proxy.ErrConflict
	forget(t, h, c, device, http.StatusUnprocessableEntity)
	if r.writes != 0 || len(pendingCleanups(t, h)) != 0 {
		t.Fatal("代理目录冲突时启动了设备清理")
	}
	f.devicesErr = nil
	forget(t, h, c, device, http.StatusNoContent)
	if len(listDevices(t, h, c)) != 0 {
		t.Fatal("设备配置残留")
	}
}

func TestForgetProxyDeviceVersion(t *testing.T) {
	h, r, c := newCleanupAPI(t)
	f := &proxyFixture{devices: []proxy.Device{{MAC: deviceNameMAC, Mode: "smart", Target: "s0123456789abcdef"}}}
	h.proxy = f
	f.action = func(q proxy.Command, _ io.Reader, _ func(proxy.Progress)) error {
		if q.Action != "device" || q.Mode != "direct" || q.MAC != deviceNameMAC || q.Revision != openwrt.Revision(f.devices[0]) {
			t.Fatal(q)
		}
		f.devices = nil
		return nil
	}
	first := listDevices(t, h, c)[0]
	if !first.ProxyConfigured {
		t.Fatal(first)
	}
	f.devices[0].Mode = "global"
	forget(t, h, c, first, 412)
	if r.writes != 0 || len(f.devices) != 1 {
		t.Fatal("过期请求清除了配置")
	}
	forget(t, h, c, listDevices(t, h, c)[0], 204)
	if len(f.devices) != 0 || len(pendingCleanups(t, h)) != 0 || len(listDevices(t, h, c)) != 0 {
		t.Fatal("代理配置残留")
	}
}
