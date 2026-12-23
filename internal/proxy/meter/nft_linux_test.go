package meter

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// 真机测试的所有网络操作都在新建的网络命名空间内执行. 先核对父子命名空间和接口.
func TestProxyMeterOpenWrt(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_PROXY_METER") != "1" {
		t.Skip("requires OpenWrt nft and network namespaces")
	}
	const parent = "CAPYBARA_TEST_METER_PARENT"
	if os.Getenv(parent) == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestProxyMeterOpenWrt$", "-test.v")
		cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d", parent, os.Getpid()))
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET, Pdeathsig: syscall.SIGKILL}
		out, err := cmd.CombinedOutput()
		t.Log(string(out))
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if strconv.Itoa(os.Getppid()) != os.Getenv(parent) {
		t.Fatal("unexpected parent")
	}
	p, err := os.Stat(fmt.Sprintf("/proc/%d/ns/net", os.Getppid()))
	if err != nil {
		t.Fatal(err)
	}
	n, err := os.Stat("/proc/self/ns/net")
	if err != nil || os.SameFile(p, n) {
		t.Fatal("expected a private network namespace", err)
	}
	ifaces, err := net.Interfaces()
	if err != nil || len(ifaces) != 1 || ifaces[0].Name != "lo" {
		t.Fatal("expected only lo", err)
	}
	m := &nftMeter{ctx: t.Context()}
	run := func(cmd string, args ...string) string {
		t.Helper()
		out, err := m.run("", cmd, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("/sbin/ip", "link", "set", "lo", "up")
	run("/sbin/ip", "addr", "add", "192.0.2.10/32", "dev", "lo")
	run("/sbin/ip", "-4", "rule", "add", "pref", "12092", "fwmark", "0x20000000/0x20000000", "lookup", "209")
	ctx, dir := t.Context(), t.TempDir()
	check := func(err error) {
		t.Helper()
		if err != nil {
			out, _ := m.run("", nftBin, "-n", "list", "ruleset")
			t.Fatalf("%v\n%s", err, out)
		}
	}
	a := Binding{Key: Key{"d1", "s1"}, Mark: 0x10000100}
	b := Binding{Key: Key{"d1", "s2"}, Mark: 0x10ffff00}
	ensure := func(list ...Binding) { t.Helper(); check(Ensure(ctx, dir, list)) }
	verify := func(up, down uint64, n int) string {
		t.Helper()
		s, err := Read(ctx, dir)
		check(err)
		if len(s.Counts) != n || s.Counts[0].Key != a.Key || s.Counts[0].Upload != up || s.Counts[0].Download != down {
			t.Fatalf("unexpected counters %+v", s)
		}
		return s.Epoch
	}
	allocate := func(keys ...Key) map[Key]uint32 {
		t.Helper()
		list := make([]Binding, len(keys))
		for i, key := range keys {
			list[i] = Binding{Key: key, Name: "新订阅名"}
		}
		out, err := Allocate(ctx, dir, list)
		check(err)
		if len(out) != len(keys) {
			t.Fatal(out)
		}
		return out
	}
	if allocate(a.Key)[a.Key] != a.Mark {
		t.Fatal("unexpected initial mark")
	}
	first := verify(0, 0, 1)
	nftUDP(t, 0)
	verify(0, 0, 1)
	nftUDP(t, a.Mark|0x40000001)
	verify(128, 228, 1)
	ensure(b)
	ensure(a)
	nftUDP(t, a.Mark)
	nftUDP(t, b.Mark)
	verify(256, 456, 2)
	s, err := Read(ctx, dir)
	check(err)
	if s.Counts[1].Upload != 128 || s.Counts[1].Download != 228 {
		t.Fatal(s)
	}
	check(Stop(ctx, dir))
	check(Stop(ctx, dir))
	verify(256, 456, 2)
	ensure(b)
	nftUDP(t, a.Mark)
	if verify(384, 684, 2) != first {
		t.Fatal("restart changed epoch")
	}
	run(nftBin, "delete", "table", "inet", "capybara_proxy_meter")
	ensure(a)
	if verify(0, 0, 2) == first {
		t.Fatal("expected a new epoch")
	}
	// 计数归属已保存, nft 批次尚未提交时进程中断. 旧连接保持可读, 重试沿用预分配的编号.
	c := Key{"d2", "s2"}
	check(withNFT(ctx, dir, func(m *nftMeter) error {
		if _, err := m.state.merge([]Binding{{Key: c}}, true); err != nil {
			return err
		}
		return m.save()
	}))
	nftUDP(t, a.Mark)
	verify(128, 228, 3)
	marks := allocate(c, b.Key, a.Key)
	if marks[c] != 0x10000200 || marks[a.Key] != a.Mark || marks[b.Key] != b.Mark {
		t.Fatal(marks)
	}
	// 模拟停用途中 dispatch 已清空, 再启动后恢复全部旧连接计数器.
	run(nftBin, "flush", "map", "inet", "capybara_proxy_meter", "dispatch")
	allocate(c)
	nftUDP(t, b.Mark)
	nftUDP(t, marks[c])
	s, err = Read(ctx, dir)
	check(err)
	for _, v := range s.Counts {
		if v.Upload != 128 || v.Download != 228 || v.Name != "新订阅名" {
			t.Fatal(s)
		}
	}
	check(Stop(ctx, dir))
	allocate()
	verify(128, 228, 3)
	list := make([]Binding, 30)
	for i := range list {
		list[i] = Binding{Key: Key{fmt.Sprintf("client-%d", i), "s1"}}
	}
	start := time.Now()
	_, err = Allocate(ctx, dir, list)
	check(err)
	installed := time.Since(start)
	start = time.Now()
	_, err = Allocate(ctx, dir, list)
	check(err)
	checked := time.Since(start)
	start = time.Now()
	verify(128, 228, 33)
	t.Logf("33 bindings, add 30 %v, verify %v, read %v, nft output %d bytes", installed, checked, time.Since(start), len(run(nftBin, "-n", "list", "table", "inet", "capybara_proxy_meter")))
	run("/sbin/ip", "-6", "rule", "add", "pref", "10000", "fwmark", "0x10000000/0x10000000", "lookup", "201")
	if Ensure(ctx, dir, []Binding{a}) == nil {
		t.Fatal("expected policy conflict")
	}
	run("/sbin/ip", "-6", "rule", "del", "pref", "10000")
	run(nftBin, "delete", "table", "inet", "capybara_proxy_meter")
	run(nftBin, "add", "table", "inet", "capybara_proxy_meter")
	if Ensure(ctx, dir, []Binding{a}) == nil || Stop(ctx, dir) == nil {
		t.Fatal("expected ownership conflict")
	}
	run(nftBin, "list", "table", "inet", "capybara_proxy_meter")
}

// 明确设置 SO_MARK, 用不同大小的 IPv4 数据包逐方向校验网络字节, 包括 IP 和 UDP 头.
func nftUDP(t *testing.T, mark uint32) {
	t.Helper()
	server, err := net.ListenPacket("udp4", "192.0.2.10:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	d := net.Dialer{Control: func(network, address string, c syscall.RawConn) error {
		var setErr error
		err := c.Control(func(fd uintptr) {
			setErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, int(mark))
		})
		if err != nil {
			return err
		}
		return setErr
	}}
	client, err := d.Dial("udp4", server.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	deadline := time.Now().Add(time.Second)
	server.SetDeadline(deadline)
	client.SetDeadline(deadline)
	buf := make([]byte, 200)
	if _, err = client.Write(buf[:100]); err != nil {
		t.Fatal(err)
	}
	_, from, err := server.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.WriteTo(buf, from); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Read(buf); err != nil {
		t.Fatal(err)
	}
}
