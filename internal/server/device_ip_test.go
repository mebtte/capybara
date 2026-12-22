package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

const deviceIPPath = sessionPath + "/device-ip"
const deviceIPBody = `{"mac":"02:ab:cd:ef:12:34","ip":"192.168.240.9","revision":"0123456789abcdef0123456789abcdef"}`

func (r *fakeRouter) DeviceIP(_ context.Context, mac string) (openwrt.DeviceIPState, error) {
	r.reads++
	ip := r.deviceIPs[mac]
	state := openwrt.DeviceIPState{MAC: mac, IP: ip, Revision: openwrt.Revision([]string{mac, ip})}
	if mac == deviceNameMAC {
		state.Subnets = []openwrt.DeviceIPSubnet{{CIDR: "192.168.240.0/24", Gateway: "192.168.240.1"}}
	}
	return state, r.failure
}

func (r *fakeRouter) SetDeviceIP(ctx context.Context, mac, revision, ip string) (openwrt.DeviceIPState, error) {
	r.writes++
	if r.writeErr != nil {
		return openwrt.DeviceIPState{}, r.writeErr
	}
	current, err := r.DeviceIP(ctx, mac)
	if err != nil {
		return current, err
	}
	if current.Revision != revision {
		return current, openwrt.ErrDeviceIPChanged
	}
	if r.deviceIPs == nil {
		r.deviceIPs = make(map[string]string)
	}
	r.deviceIPs[mac] = ip
	return r.DeviceIP(ctx, mac)
}

func (r *fakeRouter) RecoverDeviceIP(context.Context) error { return nil }

func TestDeviceIP(t *testing.T) {
	other := "02:ab:cd:ef:12:35"
	r := &fakeRouter{deviceIPs: map[string]string{other: "192.168.241.19"}}
	a := newHandler(t, r).(*api)
	var log bytes.Buffer
	a.logs = diagnostics.New(&log, &log)
	a.logs.SetDebug(nil, true)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var writer planDeadlineWriter
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		writer.ResponseWriter = w
		a.ServeHTTP(&writer, req)
	})
	change := func(mac, revision, ip string, status int, want string) string {
		t.Helper()
		path, method, body := deviceIPPath, "GET", ""
		if revision == "" {
			path += "?mac=" + strings.ToUpper(mac)
		} else {
			method = "PUT"
			body = fmt.Sprintf(`{"mac":%q,"ip":%q,"revision":%q}`, strings.ToUpper(mac), ip, revision)
		}
		earliest := time.Now().Add(60 * time.Second)
		w := settingRequest(h, c, path, method, body, nil)
		var state openwrt.DeviceIPState
		if w.Code != status || w.Header().Get("Content-Type") != "application/json" ||
			json.Unmarshal(w.Body.Bytes(), &state) != nil || state.MAC != mac || state.IP != want ||
			!openwrt.ValidRevision(state.Revision) || state.Subnets == nil {
			t.Fatalf("%s %s -> %d %s", method, path, w.Code, w.Body)
		}
		if mac == deviceNameMAC && (len(state.Subnets) != 1 || state.Subnets[0].CIDR != "192.168.240.0/24" ||
			state.Subnets[0].Gateway != "192.168.240.1") {
			t.Fatalf("missing subnet: %s", w.Body)
		}
		if method == "PUT" && writer.deadline.Before(earliest) {
			t.Fatal("save deadline")
		}
		return state.Revision
	}
	// 另一端释放其它设备的地址后仍能保存. 同一 MAC 的过期请求返回原子核对的值和可用网段.
	first := change(deviceNameMAC, "", "", 200, "")
	second := change(deviceNameMAC, "", "", 200, "")
	offline := change(other, "", "", 200, "192.168.241.19")
	change(other, offline, "", 200, "")
	saved := change(deviceNameMAC, first, "192.168.240.9", 200, "192.168.240.9")
	stale := change(deviceNameMAC, second, "192.168.240.10", 412, "192.168.240.9")
	if saved != stale {
		t.Fatal("stale revision returned")
	}
	updated := change(deviceNameMAC, stale, "192.168.240.10", 200, "192.168.240.10")
	change(deviceNameMAC, updated, "", 200, "")
	change(deviceNameMAC, "", "", 200, "")
	if strings.Contains(strings.ToLower(log.String()), deviceNameMAC) || strings.Contains(log.String(), "192.168.") ||
		strings.Contains(log.String(), first) || !strings.Contains(log.String(), "devices.ip_read") || !strings.Contains(log.String(), `"devices.ip"`) {
		t.Fatal("device IP audit")
	}
}

func TestDeviceIPValidation(t *testing.T) {
	checkSettingAuthorization(t, deviceIPPath, deviceIPBody)
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	path := deviceIPPath + "?mac=" + deviceNameMAC
	cross := func(header http.Header) { header.Set("Origin", "http://other.invalid") }
	if settingRequest(h, c, path, "GET", "", cross).Code != 403 || settingRequest(h, c, path, "PUT", deviceIPBody, nil).Code != 400 {
		t.Fatal("source or target validation")
	}
	for _, query := range []string{"", "mac=ff:ff:ff:ff:ff:ff", "mac=" + deviceNameMAC + "&mac=" + deviceNameMAC, "mac=" + deviceNameMAC + "&extra=1"} {
		if w := settingRequest(h, c, deviceIPPath+"?"+query, "GET", "", nil); w.Code != 400 {
			t.Fatalf("query %s: %d", query, w.Code)
		}
	}
	replace := func(old, new string) string { return strings.Replace(deviceIPBody, old, new, 1) }
	for _, body := range []string{
		`{}`, deviceIPBody + strings.Repeat(" ", 1024), replace(`"ip":"192.168.240.9",`, ""),
		replace(`"192.168.240.9"`, "null"), replace("192.168.240.9", "::1"), replace("192.168.240.9", "192.168.240.009"),
		replace("192.168.240.9", "0.0.0.0"), replace("192.168.240.9", "192.168.240.9/24"),
		replace(`"ip":`, `"ip":"","ip":`), replace(`"ip":`, `"hostname":"same","ip":`),
		replace("012345", "invalid"), replace(deviceNameMAC, "01:11:22:33:44:55"),
	} {
		if w := settingRequest(h, c, deviceIPPath, "PUT", body, nil); w.Code != 400 {
			t.Fatalf("invalid body %.150s: %d", body, w.Code)
		}
	}
	if r.reads != 0 || r.writes != 0 {
		t.Fatal("invalid request reached router")
	}
}

func TestDeviceIPFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	t.Cleanup(h.WaitForSetup)
	var logs bytes.Buffer
	h.logs = diagnostics.New(&logs, &logs)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		cause  error
		status int
		reason string
	}{
		{openwrt.ErrInvalidDeviceIP, 400, "invalid"},
		{openwrt.ErrDeviceIPConflict, 409, "device_ip_conflict"},
		{openwrt.ErrDeviceIPSubnet, 416, "device_ip_subnet"},
		{openwrt.ErrDeviceIPUnsupported, 422, "incompatible"},
		{openwrt.ErrHostsPending, 423, "conflict"},
		{errors.New("operation failed"), 503, "unavailable"},
		{openwrt.ErrDeviceIPRecovery, 424, "device_ip_pending"},
		{openwrt.ErrDeviceIPBlocked, 424, "device_ip_pending"},
	} {
		logs.Reset()
		r.writeErr = fmt.Errorf("private details: %w", tc.cause)
		w := settingRequest(h, c, deviceIPPath, "PUT", deviceIPBody, nil)
		if w.Code != tc.status || w.Body.Len() != 0 || strings.Contains(logs.String(), "private") ||
			!strings.Contains(logs.String(), `"reason":"`+tc.reason+`"`) {
			t.Fatalf("%v: %d %s %s", tc.cause, w.Code, w.Body, logs.String())
		}
	}
	if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0] != (recoveryTask{ID: "device-ip", State: "waiting"}) {
		t.Fatalf("pending IP task: %v", tasks)
	}
	r.failure = openwrt.ErrDeviceIPUnsupported
	if w := settingRequest(h, c, deviceIPPath+"?mac="+deviceNameMAC, "GET", "", nil); w.Code != 422 {
		t.Fatalf("unsupported lease: %d", w.Code)
	}
}
