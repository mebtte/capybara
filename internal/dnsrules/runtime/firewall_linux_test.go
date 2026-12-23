package runtime

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 仅在全新网络命名空间内用回环模拟 LAN. 覆盖真实 nft 与内核收发路径.
func TestNativeDNSFirewall(t *testing.T) {
	if _, err := os.Stat("/usr/sbin/nft"); err != nil {
		t.Skip("requires nft")
	}
	if os.Getenv("CAPYBARA_DNS_RULES_NETNS") == "" {
		bin, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		c := exec.CommandContext(t.Context(), bin, "-test.run", "^TestNativeDNSFirewall$", "-test.v")
		c.Env = append(os.Environ(), "CAPYBARA_DNS_RULES_NETNS=1")
		c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
		out, err := c.CombinedOutput()
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
			t.Skip("requires network namespaces")
		}
		if err != nil {
			t.Fatalf("%s, %s", err, out)
		}
		return
	}
	if ifs, err := net.Interfaces(); err != nil || len(ifs) != 1 || ifs[0].Name != "lo" {
		t.Fatal("需要隔离环境", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "ip", "link", "set", "lo", "up").Run(); err != nil {
		t.Fatal(err)
	}
	next, err := rules([]string{"br-lan"})
	if err != nil {
		t.Fatal(err)
	}
	next = strings.ReplaceAll(next, `"br-lan"`, `"lo"`)
	for _, last := range []string{"", next, ""} {
		if err := firewall(ctx, next, last); err != nil {
			t.Fatal(err)
		}
	}
	for _, host := range []string{"127.0.0.1", "::1"} {
		for _, proto := range []string{"tcp", "udp"} {
			t.Run(proto+host, func(t *testing.T) { checkDNSPort(t, host, proto) })
		}
	}
	if _, err := nft(ctx, "", "delete", "table", "inet", "capybara_dns"); err != nil {
		t.Fatal(err)
	}
	if err := firewall(ctx, next, next); err != nil {
		t.Fatal(err)
	}
	// 缩短续期时限模拟进程异常退出. 保留同一监听器, 确认内核恢复原 53 端口.
	short := strings.Replace(next, "timeout 25s", "timeout 300ms", 1)
	if err := firewall(ctx, short, next); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:19058")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	probe := func(want bool) {
		t.Helper()
		c, err := net.DialTimeout("tcp4", "127.0.0.1:53", time.Second)
		if err == nil {
			c.Close()
		}
		if (err == nil) != want {
			t.Fatal("续期检测异常", err)
		}
	}
	probe(true)
	time.Sleep(450 * time.Millisecond)
	probe(false)
	if err := firewall(ctx, short, short); err != nil {
		t.Fatal(err)
	}
	probe(true)
	for range 2 {
		if err := firewall(ctx, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := nft(ctx, "", "add", "table", "inet", "capybara_dns"); err != nil {
		t.Fatal(err)
	}
	if err := firewall(ctx, "", ""); err == nil {
		t.Fatal("应当保留同名表")
	}
}

func checkDNSPort(t *testing.T, host, proto string) {
	addr := net.JoinHostPort(host, "19058")
	var echo func()
	if proto == "tcp" {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		echo = func() {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			io.Copy(c, c)
		}
	} else {
		l, err := net.ListenPacket("udp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		echo = func() {
			b := make([]byte, 64)
			n, peer, err := l.ReadFrom(b)
			if err == nil {
				l.WriteTo(b[:n], peer)
			}
		}
	}
	go echo()
	c, err := net.DialTimeout(proto, net.JoinHostPort(host, "53"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	if _, err = c.Write([]byte("packet")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 6)
	if _, err = io.ReadFull(c, b); err != nil || string(b) != "packet" {
		t.Fatal(err, string(b))
	}
}
