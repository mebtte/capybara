package openwrt

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	testToken    = "0123456789abcdef0123456789abcdef"
	testPassword = " test-口令\"\\& "
	testShadow   = "user:!:0:0:99999:7:::\nroot:$mock$hash:0:0:99999:7:::\n"
	testLogin    = `"result":[0,{"ubus_rpc_session":"` + testToken + `","timeout":1}]`
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return f(req)
}

func testClient(t *testing.T) *Client {
	t.Helper()
	c := New()
	c.shadowPath = filepath.Join(t.TempDir(), "shadow")
	c.timezoneCronPath = filepath.Join(t.TempDir(), "root")
	c.timezoneRecoveryPath = filepath.Join(t.TempDir(), "timezone.json")
	c.dhcpLockPath = filepath.Join(t.TempDir(), "dhcp.lock")
	c.deviceNamePath = filepath.Join(t.TempDir(), "device-hostname.json")
	c.deviceIPPath = filepath.Join(t.TempDir(), "device-ip.json")
	if err := os.WriteFile(c.shadowPath, []byte(testShadow), 0600); err != nil {
		t.Fatal(err)
	}
	c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected RPC call")
		return nil, nil
	})
	c.run = func(*exec.Cmd) error {
		t.Fatal("unexpected ucode call")
		return nil
	}
	return c
}

func rpcResponse(member string) *http.Response {
	body := `{"jsonrpc":"2.0","id":1,` + member + `}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestLogin(t *testing.T) {
	c := testClient(t)
	c.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.String() != "http://127.0.0.1:80/ubus" || req.Header.Get("Content-Type") != "application/json" {
			t.Fatal("unexpected RPC request destination or headers")
		}
		var msg struct {
			Version string `json:"jsonrpc"`
			ID      int
			Method  string
			Params  []any
		}
		want := []any{anonymous, "session", "login", map[string]any{"username": "root", "password": testPassword, "timeout": float64(1)}}
		if json.NewDecoder(req.Body).Decode(&msg) != nil || msg.Version != "2.0" || msg.ID != 1 ||
			msg.Method != "call" || !reflect.DeepEqual(msg.Params, want) {
			t.Fatal("unexpected login payload")
		}
		return rpcResponse(testLogin), nil
	})
	if err := c.login(t.Context(), testPassword); err != nil {
		t.Fatalf("login: %v", err)
	}
}

func TestTransport(t *testing.T) {
	if New().http.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("proxy enabled")
	}
	calls := 0
	c := testClient(t)
	c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
		calls++
		res := rpcResponse(`"result":[0]`)
		res.StatusCode = http.StatusTemporaryRedirect
		res.Header = http.Header{"Location": {"https://example.invalid/"}}
		return res, nil
	})
	if _, err := c.Authenticate(t.Context(), testPassword); !errors.Is(err, errUnavailable) || calls != 1 {
		t.Fatalf("redirect: %v, requests: %d", err, calls)
	}
}

func TestRPCFailure(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		want           error
	}{
		{"bad password", `"result":[6]`, ErrUnauthorized},
		{"access denied", `"error":{"code":-32002}`, ErrUnauthorized},
		{"unknown status", `"result":[9]`, errUnavailable},
		{"server error", `"error":{"code":-32603,"message":"private data"}`, errUnavailable},
		{"anonymous session", `"result":[0,{"ubus_rpc_session":"` + anonymous + `"}]`, errResponse},
		{"nonhex session", `"result":[0,{"ubus_rpc_session":"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"}]`, errResponse},
		{"missing token", `"result":[0,{}]`, errResponse},
		{"invalid status", `"result":[null,{}]`, errResponse},
		{"missing data", `"result":[0]`, errResponse},
		{"invalid JSON", `!`, errResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			c.http.Transport = transport(func(*http.Request) (*http.Response, error) { return rpcResponse(tc.response), nil })
			if v, err := c.Authenticate(t.Context(), testPassword); v != ([32]byte{}) || err != tc.want {
				t.Fatalf("login: %v", err)
			}
		})
	}
}
