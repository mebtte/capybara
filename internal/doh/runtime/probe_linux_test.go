package runtime

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 仅替换端口, 用 Linux 的回环网段验证两条路径的源地址和实际应答.
func TestNativeProbeSource(t *testing.T) {
	requireNativeSocket(t)
	listen := func(addr string) (string, <-chan string) {
		t.Helper()
		conn, err := net.ListenPacket("udp4", addr+":0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		source := make(chan string, 1)
		go func() {
			defer close(source)
			var buf [512]byte
			n, peer, err := conn.ReadFrom(buf[:])
			if err != nil || n != 29 {
				return
			}
			source <- peer.(*net.UDPAddr).IP.String()
			buf[2], buf[3] = 0x81, 0x80
			conn.WriteTo(buf[:n], peer)
		}()
		return strconv.Itoa(conn.LocalAddr().(*net.UDPAddr).Port), source
	}
	directPort, direct := listen("127.0.0.1")
	proxyPort, proxy := listen("127.0.1.2")
	script := strings.NewReplacer("19553 + i", directPort, "19053", proxyPort).Replace(probe)
	out, err := nativeScript(t, t.TempDir(), script+`
let results = probe([{}, {target:"proxy"}]);
if (length(results) !== 2 || results[0].reason !== "" || results[1].reason !== "") {
    print(sprintf("%J", results));
    exit(1);
}`)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if a, b := <-direct, <-proxy; a != "127.0.0.1" || b != "127.0.3.1" {
		t.Fatalf("direct=%s proxy=%s", a, b)
	}
}
