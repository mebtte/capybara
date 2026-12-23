package dnsrelay

import (
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
	"golang.org/x/net/dns/dnsmessage"
)

func relaySnapshot(t *testing.T, path string) model.RelayStats {
	t.Helper()
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(time.Second))
	var stats model.RelayStats
	decoder := json.NewDecoder(conn)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&stats); err != nil {
		t.Fatal(err)
	}
	return stats
}

func TestDoHStatsSocket(t *testing.T) {
	d, _ := statsFixture(t, func([]byte) []byte { return nil })
	t.Chdir(d.dir)
	d.dir = "."
	path := model.RelaySocket
	// 模拟进程意外退出后遗留的套接字.
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	stop := d.serveStats()
	if st, err := os.Lstat(path); err != nil || st.Mode() != os.ModeSocket|0600 {
		t.Fatal(st, err)
	}
	before := relaySnapshot(t, path)
	d.query(t.Context(), netip.MustParseAddr("127.0.0.1"), 1, dnsQuery(t, "dns.example", dnsmessage.TypeA))
	after := relaySnapshot(t, path)
	stop()
	if before.Epoch == "" || before.Epoch != after.Epoch || before.Counters[1].Queries != 0 ||
		after.Counters[1] != (model.DoHCounter{Queries: 1, Errors: 1}) {
		t.Fatal(before, after)
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("套接字清理失败", err)
	}
	if err = os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	d.serveStats()()
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing" {
		t.Fatal("已有文件被覆盖", err)
	}
}
