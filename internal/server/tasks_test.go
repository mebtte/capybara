package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/tasks"
)

type fakeTasks struct {
	change         openwrt.TaskChange
	history        openwrt.TaskHistoryQuery
	starts, writes int
	failure        error
	recoverErr     func() error
}

func (f *fakeTasks) Index(_ context.Context, id string) (openwrt.TaskIndex, error) {
	return openwrt.TaskIndex{Tasks: []openwrt.TaskInfo{{Task: tasks.Task{ID: id}}}}, nil
}
func (f *fakeTasks) Clock(context.Context) (time.Time, string, error) {
	return time.Unix(1800000000, 0).UTC(), "UTC", nil
}
func (f *fakeTasks) Change(_ context.Context, c openwrt.TaskChange) (string, error) {
	f.writes++
	f.change = c
	return strings.Repeat("a", 32), f.failure
}
func (f *fakeTasks) Start(context.Context, string, string) (tasks.Run, error) {
	f.starts++
	return tasks.Run{ID: 1}, f.failure
}
func (f *fakeTasks) History(_ context.Context, query openwrt.TaskHistoryQuery) (any, error) {
	f.history = query
	return []tasks.Run{}, f.failure
}
func (f *fakeTasks) Recover(context.Context) error {
	if f.recoverErr != nil {
		return f.recoverErr()
	}
	return nil
}

const sampleTask = `{"id":"","revision":"","timezone":"UTC","name":"sample","code":"printf example","interpreter":"sh","timeout":10,"plans":[{"enabled":true,"kind":"daily","cron":"0 10 * * *"}]}`

func TestTaskRequest(t *testing.T) {
	h := newHandler(t, &fakeRouter{}).(*api)
	defer h.WaitForSetup()
	f := new(fakeTasks)
	h.runtime.Tasks = f
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	target := `{"id":"` + strings.Repeat("a", 32) + `","revision":"` + strings.Repeat("1", 64) + `"}`
	for _, action := range []string{"/run", "/reboot", "/save", "/repair", "/delete", "/history", "/preview", "/detail", "/output"} {
		body := target
		if action == "/save" {
			body = sampleTask
		}
		for _, tc := range []struct {
			cookie *http.Cookie
			edit   func(http.Header)
			want   int
		}{
			{nil, archiveHeaders, 401}, {c, nil, 403},
			{c, func(header http.Header) { archiveHeaders(header); header.Set("Origin", "https://external.example") }, 403},
			{c, func(header http.Header) { archiveHeaders(header); header.Del("X-Capybara-Request") }, 403},
		} {
			w := settingRequest(h, tc.cookie, tasksPath+action, "POST", body, tc.edit)
			if w.Code != tc.want {
				t.Fatal(action, w.Code)
			}
		}
		if w := settingRequest(h, c, tasksPath+action, "GET", "", nil); w.Code != 405 {
			t.Fatal(w.Code)
		}
	}
	send := func(path, body string, status int) string {
		t.Helper()
		w := settingRequest(h, c, tasksPath+path, "POST", body, archiveHeaders)
		if w.Code != status {
			t.Fatal(path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, body := range []string{
		sampleTask + "{}", strings.Replace(sampleTask, `"enabled":true`, `"enabled":null`, 1),
		strings.Replace(sampleTask, `"enabled":true,`, "", 1),
		strings.Replace(sampleTask, `"enabled":true`, `"enabled":true,"enabled":true`, 1),
		strings.Replace(sampleTask, `"id":""`, `"id":null`, 1),
		strings.Replace(sampleTask, `"id":""`, `"id":"../../root"`, 1),
		strings.Replace(sampleTask, "printf example", strings.Repeat("x", 65537), 1),
		strings.Replace(sampleTask, "0 10 * * *", `0 10 * * *\n1 2 3 4 5`, 1),
		strings.Replace(sampleTask, `"sh"`, `"/bin/other"`, 1),
	} {
		send("/save", body, 400)
	}
	send("/run", sampleTask, 400)
	send("/delete", `{"id":"","revision":""}`, 400)
	send("/run?x=1", target, 400)
	send("/other", target, 404)
	if f.starts != 0 || f.writes != 0 {
		t.Fatal("unconfirmed task mutation")
	}
	if out := send("/preview", `{"plans":[{"kind":"cron","enabled":true,"cron":"61 * * * *"}]}`, 400); !strings.Contains(out, "分钟") {
		t.Fatal(out)
	}
	send("/preview", `{"plans":[]}`, 200)
	send("/save", sampleTask, 200)
	if f.writes != 1 || f.change.Definition == nil || f.change.Definition.Code != "printf example" || !f.change.Definition.Plans[0].Enabled {
		t.Fatal(f.change)
	}
	send("/run", target, 200)
	send("/repair", target, 204)
	if !f.change.Repair || f.starts != 1 {
		t.Fatal(f)
	}
	send("/delete", target, 204)
	if f.change.Repair || f.change.Definition != nil {
		t.Fatal(f)
	}
	for err, status := range map[error]int{openwrt.ErrTaskChanged: 412, openwrt.ErrCronMissing: 424, tasks.ErrBusy: 423, openwrt.ErrCronConflict: 409, openwrt.ErrTaskNotFound: 404} {
		f.failure = err
		send("/run", target, status)
	}
}

func TestTaskHistoryQuery(t *testing.T) {
	h := newHandler(t, &fakeRouter{}).(*api)
	defer h.WaitForSetup()
	f := new(fakeTasks)
	h.runtime.Tasks = f
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	id := strings.Repeat("a", 32)
	task := `{"id":"` + id + `"`
	for _, tc := range []struct {
		path, body string
		want       openwrt.TaskHistoryQuery
	}{
		{"/history", `{"id":""}`, openwrt.TaskHistoryQuery{}},
		{"/history", task + `}`, openwrt.TaskHistoryQuery{ID: id, Limit: 100}},
		{"/history", task + `,"before":78,"limit":31}`, openwrt.TaskHistoryQuery{ID: id, Before: 78, Limit: 31}},
		{"/output", task + `,"runId":78}`, openwrt.TaskHistoryQuery{ID: id, RunID: 78}},
	} {
		w := settingRequest(h, c, tasksPath+tc.path, "POST", tc.body, archiveHeaders)
		if w.Code != 200 || f.history != tc.want {
			t.Fatal(tc.body, w.Code, f.history)
		}
	}
	for _, body := range []string{
		`{"id":null}`, `{"id":"","before":12}`, `{"id":"","limit":1}`, task + `,"runId":1}`,
		task + `,"before":0}`, task + `,"before":null}`, task + `,"before":1,"before":2}`,
		task + `,"limit":0}`, task + `,"limit":101}`, task + `,"limit":null}`, task + `,"limit":0.5}`,
	} {
		if w := settingRequest(h, c, tasksPath+"/history", "POST", body, archiveHeaders); w.Code != 400 {
			t.Fatal(body, w.Code)
		}
	}
}

func TestTaskRecoveryQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		var calls atomic.Int32
		f := &fakeTasks{recoverErr: func() error {
			switch calls.Add(1) {
			case 1:
				return openwrt.ErrCronConflict
			case 2:
				return errors.New("temporary")
			}
			return nil
		}}
		h.runtime.Tasks = f
		h.AdoptSystemConfig(t.Context())
		report := readRecovery(t, h, c)
		if len(report.Tasks) != 1 || report.Tasks[0].ID != "tasks" || report.Tasks[0].State != "blocked" {
			t.Fatal(report)
		}

		body := `{"id":"tasks","expected":"` + report.Revision + `"}`
		if got := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders); got.Code != 202 {
			t.Fatal(got.Code)
		}
		synctest.Wait()
		if got := readRecovery(t, h, c); len(got.Tasks) != 1 || got.Tasks[0].State != "waiting" {
			t.Fatal(got)
		}

		time.Sleep(time.Minute)
		if got := readRecovery(t, h, c); len(got.Tasks) != 0 {
			t.Fatal(got)
		}
	})
}
