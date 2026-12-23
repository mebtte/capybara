package runtime

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func udpListener(t *testing.T) (net.PacketConn, string) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, strconv.Itoa(conn.LocalAddr().(*net.UDPAddr).Port)
}

func nativeProbe(t *testing.T, ports []string) []string {
	t.Helper()
	script := strings.NewReplacer("19553 + i", "providers[i]", "providers[i].target", "false", "start + 4000", "start + 1000").Replace(probe)
	script += fmt.Sprintf("\nprint(sprintf(\"%%J\", probe([%s])));", strings.Join(ports, ","))
	out, err := nativeScript(t, t.TempDir(), script)
	var results []struct {
		LatencyMs int
		Reason    string
	}
	if err != nil || json.Unmarshal(out, &results) != nil || len(results) != len(ports) {
		t.Fatalf("%v: %s", err, out)
	}
	var reasons []string
	for _, result := range results {
		if (result.Reason == "") != (result.LatencyMs > 0) {
			t.Fatal(result)
		}
		reasons = append(reasons, result.Reason)
	}
	return reasons
}

func requireNativeSocket(t *testing.T) {
	t.Helper()
	if _, err := nativeScript(t, t.TempDir(), `require("socket");`); err != nil && os.Getenv("CAPYBARA_UCODE_LIB") == "" {
		t.Skip("requires ucode-mod-socket")
	}
}

// 真实回环 UDP 应答覆盖乱序返回、超时、错误码和问题字段校验.
func TestNativeProbe(t *testing.T) {
	requireNativeSocket(t)
	var ports []string
	for _, mode := range []string{"timeout", "ok", "nxdomain", "servfail", "different", "truncated"} {
		conn, port := udpListener(t)
		ports = append(ports, port)
		go func() {
			var buf [512]byte
			n, src, err := conn.ReadFrom(buf[:])
			if err != nil || n != 29 {
				return
			}
			buf[2], buf[3] = 0x81, 0x80
			switch mode {
			case "timeout":
				return
			case "ok":
				time.Sleep(20 * time.Millisecond)
			case "nxdomain":
				buf[3] |= 3
			case "servfail":
				buf[3] |= 2
			case "different":
				buf[13]++
			case "truncated":
				buf[2] |= 2
			}
			conn.WriteTo(buf[:n], src)
		}()
	}
	if reasons := nativeProbe(t, ports); strings.Join(reasons, ",") != "timeout,,,dns,dns,dns" {
		t.Fatal(reasons)
	}
}

// 可选集成测试. https-dns-proxy 在临时端口连接测试 HTTPS 服务,
// 证书、引导和上游都限定在本机. 通过环境变量使用隔离解包的官方程序.
func TestNativeHTTPSProxy(t *testing.T) {
	path := os.Getenv("CAPYBARA_DOH_PROXY")
	if path == "" {
		t.Skip("requires the path to an isolated https-dns-proxy")
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil || req.Method != "POST" || req.URL.Path != "/dns-query" || len(body) < 29 {
			w.WriteHeader(400)
			return
		}
		body[2], body[3] = 0x81, 0x83
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(body)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	dir := t.TempDir()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	// 让降权后的代理进程读取本次测试的公钥证书.
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Chmod(d, 0711); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), cert, 0644); err != nil {
		t.Fatal(err)
	}
	portListener, port := udpListener(t)
	portListener.Close()
	_, bootstrap := udpListener(t)
	cmd := exec.CommandContext(t.Context(), path, "-u", "nobody", "-g", "nogroup", "-a", "127.0.0.1", "-p", port,
		"-b", "127.0.0.1:"+bootstrap, "-r", server.URL+"/dns-query", "-C", filepath.Join(dir, "cert.pem"))
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if lib := os.Getenv("CAPYBARA_DOH_LIB"); lib != "" {
		cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+lib)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	for range 8 {
		time.Sleep(250 * time.Millisecond)
		if nativeProbe(t, []string{port})[0] == "" {
			return
		}
	}
	t.Fatal("local proxy failed to resolve the test domain")
}
