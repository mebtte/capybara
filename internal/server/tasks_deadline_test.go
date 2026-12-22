package server

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

// 经过完整 HTTP 处理链捕获写期限, 同时验证日志包装器支持 ResponseController.
type planDeadlineWriter struct {
	http.ResponseWriter
	deadline time.Time
}

func (w *planDeadlineWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

func TestTaskWriteDeadline(t *testing.T) {
	manager := &fakeTasks{}
	h := newHandler(t, &fakeRouter{}).(*api)
	h.runtime.Tasks = manager
	cookie := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body string, session *http.Cookie, status int, extend bool) {
		t.Helper()
		var writer planDeadlineWriter
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writer.ResponseWriter = w
			h.ServeHTTP(&writer, r)
		})
		earliest := time.Now().Add(45 * time.Second)
		path := tasksPath
		if method == "POST" {
			path += "/save"
		}
		res := settingRequest(handler, session, path, method, body, archiveHeaders)
		latest := time.Now().Add(45 * time.Second)
		if res.Code != status {
			t.Fatalf("%s: status=%d, want %d", method, res.Code, status)
		}
		if extend {
			if writer.deadline.Before(earliest) || writer.deadline.After(latest) {
				t.Fatalf("%s: deadline=%v, want [%v, %v]", method, writer.deadline, earliest, latest)
			}
		} else if !writer.deadline.IsZero() {
			t.Fatalf("%s: unexpected deadline %v", method, writer.deadline)
		}
	}
	check("GET", "", cookie, 200, false)
	check("POST", rebootTaskBody, nil, 401, false)
	check("POST", `{"action":"reboot"}`, cookie, 400, false)
	check("POST", rebootTaskBody, cookie, 200, true)
	manager.failure = errors.New("clock unavailable")
	check("POST", rebootTaskBody, cookie, 503, true)
}
