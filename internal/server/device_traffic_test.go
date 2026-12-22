package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
	"testing/synctest"

	"capybara/internal/openwrt"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

const (
	trafficPath  = sessionPath + "/device-traffic"
	trafficQuery = "?mac=02%3AAB%3ACD%3AEF%3A12%3A34"
	trafficMAC   = "02:ab:cd:ef:12:34"
)

func (r *fakeRouter) CommitTraffic(context.Context, string, string, openwrt.Traffic) error {
	return nil
}
func (r *fakeRouter) TrafficDaily(context.Context) (bool, error) {
	return r.zone != "monthly", r.failure
}
func (r *fakeRouter) TrafficFiles(context.Context) (openwrt.TrafficFiles, error) {
	return openwrt.TrafficFiles{Days: []string{"2026-12-18", "2026-12-16"}}, nil
}
func (r *fakeRouter) TrafficDay(_ context.Context, day string) (map[string]openwrt.Traffic, error) {
	count := uint64(100)
	if day == "" {
		count = 12
	}
	return map[string]openwrt.Traffic{trafficMAC: {Upload: count, Download: count * 2}}, r.failure
}

func TestDeviceTrafficAuthorization(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		method, query string
		cookie        *http.Cookie
		want          int
	}{
		{"GET", trafficQuery, nil, 401}, {"PUT", trafficQuery, c, 405}, {"GET", "", c, 400}, {"GET", "?mac=01:00:00:00:00:01", c, 400},
		{"GET", trafficQuery + "&mac=other", c, 400},
	} {
		if got := settingRequest(h, tc.cookie, trafficPath+tc.query, tc.method, "", nil); got.Code != tc.want {
			t.Fatalf("%s %s: %d", tc.method, tc.query, got.Code)
		}
	}
}

func readDeviceTraffic(t *testing.T, h http.Handler, c *http.Cookie) traffic.Report {
	t.Helper()
	// 等待所有协程进入阻塞或结束. 即使后台停在归档读取, HTTP 也应已返回本次实时采样.
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		ctx, cancel := context.WithCancel(t.Context())
		req := httptest.NewRequestWithContext(ctx, "GET", trafficPath+trafficQuery, nil)
		req.AddCookie(c)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		// 模拟 net/http 返回响应时取消请求上下文, 后台汇总应独立完成.
		cancel()
		done <- w
	}()
	synctest.Wait()
	var got *httptest.ResponseRecorder
	select {
	case got = <-done:
	default:
		t.Fatal("live request waiting for history")
	}
	var data traffic.Report
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &data) != nil || data.MAC != trafficMAC ||
		data.Start.IsZero() || data.States[0] != "ready" {
		t.Fatalf("traffic: %d %s", got.Code, got.Body)
	}
	return data
}

func TestDeviceTraffic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{})
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		if first := readDeviceTraffic(t, h, c); first.Totals[0].Upload != 12 {
			t.Fatalf("initial sample: %+v", first)
		}
		data := readDeviceTraffic(t, h, c)
		if data.States != [5]string{"ready", "ready", "ready", "ready", "ready"} ||
			data.Totals[0].Upload != 12 || data.Totals[1].Download != 224 || data.Totals[4].Upload != 112 ||
			len(data.Daily) != 2 || data.Daily[0].Traffic != data.Totals[0] || data.Daily[0].Date != "2026-12-18" ||
			data.Daily[1].Date != "2026-12-16" || data.Daily[1].Upload != 100 || data.Daily[1].State != "ready" {
			t.Fatalf("complete report: %+v", data)
		}
	})
}

func TestDeviceListSevenDayTotals(t *testing.T) {
	const idle = "02:ab:cd:ef:12:35"
	router := &fakeRouter{devices: []openwrt.Device{
		{MAC: trafficMAC, Connection: "wired"}, {MAC: idle, Connection: "wired"},
	}}
	h := newHandler(t, router).(*api)
	// 路由器日期为 12 月 18 日. 12 日是近7天的首日, 11 日在窗口外.
	for _, day := range []string{"2026-12-11", "2026-12-12"} {
		counts := map[string]store.TrafficCounts{trafficMAC: {Upload: 5, Download: 10}}
		if err := h.db.ArchiveTrafficDay(t.Context(), day, day, counts); err != nil {
			t.Fatal(err)
		}
	}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	read := func() map[string]uint64 {
		t.Helper()
		resp := settingRequest(h, c, devicesPath, "GET", "", nil)
		var data struct {
			Devices []openwrt.Device  `json:"devices"`
			Totals  map[string]uint64 `json:"traffic7d"`
		}
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &data) != nil || len(data.Devices) != 2 {
			t.Fatal(resp.Code, resp.Body.String())
		}
		return data.Totals
	}
	// 合并当天读数, 前天的原始文件和窗口内的归档. 设备离线后仍可查看同一份统计.
	for range 2 {
		got := read()
		if zero, ok := got[idle]; !ok || zero != 0 || got[trafficMAC] != 112+224+5+10 || len(got) != 2 {
			t.Fatal(got)
		}
		router.devices = router.devices[1:]
	}
	router.zone = "monthly"
	if totals := read(); totals != nil {
		t.Fatal(totals)
	}
}

type blockedTrafficRouter struct {
	*fakeRouter
	release chan struct{}
	reads   int
	current uint64
}

func (r *blockedTrafficRouter) TrafficFiles(context.Context) (openwrt.TrafficFiles, error) {
	return openwrt.TrafficFiles{Days: []string{"2026-12-17", "2026-12-14", "2026-11-08"}}, nil
}

func (r *blockedTrafficRouter) TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error) {
	switch day {
	case "":
		r.current++
		return map[string]openwrt.Traffic{trafficMAC: {Upload: r.current, Download: 2 * r.current}}, nil
	case "2026-11-08":
		// 40 天前的记录只属于近 90 天. 控制它先阻塞再报错, 覆盖两个阶段的连续轮询.
		r.reads++
		select {
		case <-r.release:
			return nil, errors.New("archive unavailable")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return r.fakeRouter.TrafficDay(ctx, day)
}

func TestDeviceTrafficArchiveFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &blockedTrafficRouter{fakeRouter: &fakeRouter{}, release: make(chan struct{})}
		unblock := sync.OnceFunc(func() { close(r.release) })
		defer unblock()
		h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db")))
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		for sample := uint64(1); sample <= 2; sample++ {
			data := readDeviceTraffic(t, h, c)
			if data.Totals[0].Upload != sample || data.States[4] != "loading" || r.reads != 1 {
				t.Fatalf("blocked archive: %+v reads=%d", data, r.reads)
			}
		}
		unblock()
		synctest.Wait()
		for sample := uint64(3); sample <= 4; sample++ {
			data := readDeviceTraffic(t, h, c)
			if data.States != [5]string{"ready", "ready", "ready", "ready", "incomplete"} ||
				data.Totals[0].Download != 2*sample || data.Totals[1].Upload != 100+sample ||
				data.Totals[2].Upload != 200+sample || data.Totals[3].Upload != 200+sample || r.reads != 1 {
				t.Fatalf("failed archive: %+v reads=%d", data, r.reads)
			}
		}
	})
}

func TestUnavailableDeviceTraffic(t *testing.T) {
	for _, tc := range []struct {
		r    *fakeRouter
		want int
	}{
		{&fakeRouter{zone: "monthly"}, 409}, {&fakeRouter{}, 503}, {&fakeRouter{}, 424}, {&fakeRouter{}, 502},
	} {
		h := newHandler(t, tc.r)
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		switch tc.want {
		case 424:
			tc.r.failure = openwrt.ErrNLBWMissing
		case 502:
			tc.r.failure = openwrt.ErrNLBWStopped
		case 503:
			tc.r.failure = errors.New("unavailable")
		}
		got := settingRequest(h, c, "/api/session/device-traffic?mac=02:11:22:33:44:55", "GET", "", nil)
		if got.Code != tc.want {
			t.Fatalf("got %d, want %d", got.Code, tc.want)
		}
	}
}

type storageRouter struct {
	*fakeRouter
	recovered bool
	reads     int
}

func (r *storageRouter) TrafficFiles(context.Context) (openwrt.TrafficFiles, error) {
	available := uint64(0)
	if r.recovered {
		available = 5 << 20
		return openwrt.TrafficFiles{Managed: true, Available: &available}, nil
	}
	return openwrt.TrafficFiles{Days: []string{"2026-12-16", "2026-12-15"}, Managed: true, Available: &available}, nil
}

func (r *storageRouter) TrafficDevice(context.Context, string) (openwrt.Traffic, bool, error) {
	r.reads++
	return openwrt.Traffic{Upload: 7}, true, nil
}

func TestDeviceTrafficStorage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &storageRouter{fakeRouter: &fakeRouter{}}
		h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db"))).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		readDeviceTraffic(t, h, c)
		got := readDeviceTraffic(t, h, c)
		if got.Storage == nil || got.Storage.OverdueDays != 1 || got.Storage.LowSpaceBytes == nil || *got.Storage.LowSpaceBytes != 0 ||
			got.Totals[0].Upload != 7 || got.Totals[4].Upload != 207 || r.reads != 1 {
			t.Fatal(got, got.Storage, r.reads)
		}
		r.recovered = true
		h.traffic.Invalidate()
		readDeviceTraffic(t, h, c)
		if got := readDeviceTraffic(t, h, c); got.Storage != nil || got.Totals[4].Upload != 7 || r.reads != 2 {
			t.Fatal(got, got.Storage, r.reads)
		}
	})
}
