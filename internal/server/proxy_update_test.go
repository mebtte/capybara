package server

import (
	"io"
	"net/http"
	"testing"
	"testing/synctest"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

func TestProxyCheckUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, c := newCleanupAPI(t)
		revision := openwrt.Revision("proxy")
		calls := 0
		h.proxy = &proxyFixture{action: func(q proxy.Command, body io.Reader, report func(proxy.Progress)) error {
			calls++
			if q.Action != "check-update" || q.Revision != revision || body != nil {
				t.Error(q)
			}
			if calls == 1 {
				return proxy.ErrPackage
			}
			return nil
		}}
		// 其他功能使用软件包锁期间仍可检查新版本, 安装要等锁释放.
		h.packages.Lock()
		defer h.packages.Unlock()
		if w := settingRequest(h, c, proxyPath, "GET", "", nil); w.Code != 200 || calls != 0 {
			t.Fatal(w.Code, calls)
		}
		for _, want := range []string{"failed", "success"} {
			body := `{"action":"check-update","revision":"` + revision + `"}`
			w := settingRequest(h, c, proxyPath, "POST", body, archiveHeaders)
			synctest.Wait()
			task := h.proxyTask.current()
			if w.Code != 202 || task.Action != "check-update" || task.State != want {
				t.Fatal(w.Code, task)
			}
		}
		w := settingRequest(h, c, proxyPath, "POST", `{"action":"update","revision":"`+revision+`"}`, archiveHeaders)
		if w.Code != 423 || calls != 2 {
			t.Fatal(w.Code, calls)
		}
	})
}

func TestProxyUploadReleaseSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, c := newCleanupAPI(t)
		revision := openwrt.Revision("proxy")
		path := proxyPath + "/upload?revision=" + revision
		const archive = "release archive"
		calls := 0
		h.proxy = &proxyFixture{size: int64(len(archive)), action: func(q proxy.Command, body io.Reader, report func(proxy.Progress)) error {
			calls++
			data, err := io.ReadAll(body)
			if err != nil || string(data) != archive || q.Action != "upload" || q.Revision != revision {
				t.Error(q, string(data), err)
			}
			return err
		}}
		for _, tc := range []struct {
			data string
			want int
		}{{archive[:len(archive)-1], 400}, {archive + "!", 400}, {archive, 202}} {
			w := settingRequest(h, c, path, "POST", tc.data, func(header http.Header) {
				archiveHeaders(header)
				header.Set("Content-Type", "application/octet-stream")
			})
			if w.Code != tc.want {
				t.Fatal(w.Code, w.Body)
			}
		}
		synctest.Wait()
		if calls != 1 || h.proxyTask.current().State != "success" {
			t.Fatal(calls, h.proxyTask.current())
		}
	})
}
