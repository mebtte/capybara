package openwrt

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sync/atomic"
	"time"
)

const (
	endpoint    = "http://127.0.0.1:80/ubus"
	anonymous   = "00000000000000000000000000000000"
	maxResponse = 1 << 20
)

var (
	ErrUnauthorized = errors.New("openwrt: invalid credentials or disabled account")
	errUnavailable  = errors.New("openwrt: local service unavailable")
	errResponse     = errors.New("openwrt: invalid RPC response")
)

type Client struct {
	// 在无线写锁内采集即将重载的接口, 由服务启动时绑定到流量历史库.
	BeforeWiFiCommit     func(context.Context)
	eventScope           atomic.Pointer[deviceEventScope]
	deviceReads          atomic.Int32
	cpu                  cpuSampler
	wan                  wanSampler
	timezoneCronPath     string
	timezoneRecoveryPath string
	dhcpLockPath         string
	deviceNamePath       string
	deviceIPPath         string
	managementPorts      string
	accessReady          bool
	limitsCleared        bool
	dohVerify            func(context.Context) error
	dohRoot              string
	dohProxy             DoHProxy
	limitRoot            string
	wifiRoot             string
	// wifiWrites 保护. 等待频段启动时只重查运行状态, 保留正在进行的 DFS 检测.
	wifiWaiting map[string]string
	// 仅同一进程复用已完成的核验. 服务重新启动时从正式 UCI 重新判断.
	wifiCleanup  map[string]wifiJournal
	wifiRecovery atomic.Uint32
	http         *http.Client
	shadowPath   string
	run          func(*exec.Cmd) error
	stat         func(string) (os.FileInfo, error)
}

func New() *Client {
	// 口令只发送到本机 uhttpd. 使用独立传输层, 固定地址并关闭代理和跳转.
	return &Client{
		cpu:                  cpuSampler{read: readCPUTimes},
		wan:                  wanSampler{read: readWANBytes},
		shadowPath:           "/etc/shadow",
		timezoneCronPath:     RootCrontabPath,
		timezoneRecoveryPath: "/var/run/capybara-timezone.json",
		dhcpLockPath:         "/var/run/capybara-dhcp.lock",
		deviceNamePath:       "/var/run/capybara-device-hostname.json",
		deviceIPPath:         "/var/run/capybara-device-ip.json",
		run:                  (*exec.Cmd).Run,
		stat:                 os.Stat,
		http: &http.Client{
			Timeout:       5 * time.Second,
			Transport:     &http.Transport{Proxy: nil, IdleConnTimeout: 30 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *Client) login(ctx context.Context, password string) error {
	// rpcd 可能复用 LuCI 正在等待配置确认的会话. 这里只校验并丢弃 SID,
	// 让 rpcd 自行管理原会话的生命周期, 新建会话的超时设为 1 秒.
	params := map[string]any{"username": "root", "password": password, "timeout": 1}
	request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "call", "params": []any{anonymous, "session", "login", params}}
	body, err := json.Marshal(request)
	if err != nil {
		return errUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errUnavailable
	}
	// 限定响应大小并只返回固定错误, 避免上游错误信息回显口令或会话.
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return errResponse
	}
	return decodeLogin(data)
}

func decodeLogin(data []byte) error {
	var r struct {
		Version string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Error   *struct {
			Code int `json:"code"`
		} `json:"error"`
		Result []json.RawMessage `json:"result"`
	}
	if json.Unmarshal(data, &r) != nil || r.Version != "2.0" || r.ID != 1 {
		return errResponse
	}
	if r.Error != nil {
		if r.Error.Code == -32001 || r.Error.Code == -32002 {
			return ErrUnauthorized
		}
		return errUnavailable
	}
	var code *int
	if len(r.Result) == 0 || json.Unmarshal(r.Result[0], &code) != nil || code == nil {
		return errResponse
	}
	if *code == 6 { // UBUS_STATUS_PERMISSION_DENIED
		return ErrUnauthorized
	}
	if *code != 0 {
		return errUnavailable
	}
	var session struct {
		Token string `json:"ubus_rpc_session"`
	}
	if len(r.Result) != 2 || json.Unmarshal(r.Result[1], &session) != nil || len(session.Token) != len(anonymous) || session.Token == anonymous {
		return errResponse
	}
	if _, err := hex.DecodeString(session.Token); err != nil {
		return errResponse
	}
	return nil
}
