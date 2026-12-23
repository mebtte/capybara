package dnsrelay

import (
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// 模拟本机私有规则服务, 核对本地域, 规则命中, 放行及服务退出时的出口选择.
func TestDeviceRules(t *testing.T) {
	dir, err := os.MkdirTemp("", "relay-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(dir)
	path := dir + "/dns"
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			var name [255]byte
			if _, err := io.ReadFull(c, name[:1]); err == nil {
				n := int(name[0])
				if _, err := io.ReadFull(c, name[:n]); err == nil {
					if strings.HasPrefix(string(name[:n]), "ad.") {
						io.WriteString(c, `{"Action":"block"}`)
					} else {
						io.WriteString(c, "{}")
					}
				}
			}
			c.Close()
		}
	}()
	defer func() { l.Close(); <-done }()
	client := netip.MustParseAddr("192.0.2.20")
	r := resolver{ruleSocket: path, local: domainSet([]string{"+.lan"}, true),
		direct: domainSet([]string{"direct.example"}, false),
		system: fixedAnswers("192.0.2.1", ""),
		exits:  map[string]exchange{"s1": fixedAnswers("192.0.2.2", "")},
	}
	query := func(ctx context.Context, s string) []byte {
		return r.resolve(ctx, client, dnsQuery(t, s, dnsmessage.TypeA), nil)
	}
	for _, mode := range []string{"global", "smart"} {
		r.clients = map[netip.Addr]string{client: mode + "-s1"}
		checkIP(t, query(t.Context(), "ad.lan"), "192.0.2.1")
		checkIP(t, query(t.Context(), "unmatched.example"), "192.0.2.2")
		for _, name := range []string{"ad.example", "ad.direct.example"} {
			var msg dnsmessage.Message
			if err := msg.Unpack(query(t.Context(), name)); err != nil || msg.RCode != dnsmessage.RCodeNameError {
				t.Fatal(mode, name, msg, err)
			}
		}
		want := "192.0.2.2"
		if mode == "smart" {
			want = "192.0.2.1"
		}
		checkIP(t, query(t.Context(), "direct.example"), want)
	}
	l.Close()
	checkIP(t, query(t.Context(), "ad.example"), "192.0.2.2")
}
