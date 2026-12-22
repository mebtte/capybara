package openwrt

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

func TestDoHExternalDNS(t *testing.T) {
	f := newDoHFixture(t, false)
	const path = "/var/etc/dnsmasq.conf.main"
	encrypted := f.dns.encrypted("ordered")
	const include = "conf-file=/etc/dnsmasq.conf\nconf-dir=/tmp/dnsmasq.d\n"
	f.write("/tmp/dnsmasq.d/local", "server=/test.lan/192.168.1.2\n")
	f.write(path, include+"server=9.9.9.9\n")
	f.write("/etc/dnsmasq.conf", "local=/lan/\n")
	if err := f.inspectDoHDNS(f.dns, false); err != nil {
		t.Fatal(err)
	}
	if err := f.inspectDoHDNS(encrypted, true); err == nil {
		t.Fatal("original settings still active")
	}
	f.write(path, include+"no-resolv\nstrict-order\nservers-file="+dohServers+"\n")
	if err := f.inspectDoHDNS(encrypted, true); err != nil {
		t.Fatal(err)
	}
	for _, conf := range []string{"server=1.1.1.1", "server=/#/1.1.1.1", "servers-file=/other", "conf-script=/other", "all-servers"} {
		f.write("/etc/dnsmasq.conf", conf)
		if err := f.inspectDoHDNS(encrypted, true); err == nil {
			t.Fatalf("accepted %s", conf)
		}
	}
}

func TestDoHLocalQuery(t *testing.T) {
	for _, invalid := range []bool{true, false} {
		listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		listener.SetDeadline(time.Now().Add(2 * time.Second))
		go func() {
			buf := make([]byte, 4096)
			n, peer, err := listener.ReadFrom(buf)
			var msg dnsmessage.Message
			if err != nil || msg.Unpack(buf[:n]) != nil || len(msg.Questions) != 1 {
				return
			}
			if invalid {
				msg.ID++
			}
			msg.Response = true
			msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: msg.Questions[0].Name, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, 5}}}}
			reply, _ := msg.Pack()
			listener.WriteTo(reply, peer)
		}()
		if localDoHQuery(t.Context(), listener.LocalAddr().String()) == invalid {
			t.Fatal(invalid)
		}
	}
}

func TestDoHUnexpectedBootEntry(t *testing.T) {
	f := newDoHFixture(t, false)
	state := f.status("disabled")
	f.write(dohStartLink, "administrator")
	state.Config.Enabled = true
	err := f.ApplyDoH(t.Context(), doh.Command{Action: "apply", Revision: state.Revision, Config: state.Config})
	if !errors.Is(err, doh.ErrConflict) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(f.dohPath(dohStartLink)); string(data) != "administrator" {
		t.Fatal("boot entry replaced")
	}
}

// 只读核对开发虚拟机的原始 DNS 环境. 所有写入测试使用各自的临时目录.
func TestDoHOpenWrtRead(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_DOH_READ") != "1" {
		t.Skip("requires default OpenWrt VM")
	}
	c := New()
	s, err := c.readDoH(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.inspectDoHDNS(s.Image.DNS, false); err != nil {
		t.Fatal(err)
	}
	status, err := c.DoH(t.Context())
	if err != nil || !status.Config.Fallback || status.State != "missing" && status.State != "disabled" {
		t.Fatal(status.State, err)
	}
}
