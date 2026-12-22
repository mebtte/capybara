package dnsrelay

import (
	"context"
	"net/netip"
	"os"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// 复用同一个设备地址和分组 ID, 模拟 DNS 查询期间编辑分组成员.
func TestRuntimeReload(t *testing.T) {
	dir := t.TempDir()
	rt := runtime{root: dir, dir: dir}
	client := netip.MustParseAddr("192.168.241.176")
	packet := dnsQuery(t, "www.google.com", dnsmessage.TypeA)
	replace := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(dir+"/new", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir+"/new", dir+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(version string) {
		replace("dns.json", `{"template":"`+version+`","clients":{"192.168.241.176":"global-s1"},"egress":{"s1":"127.1.2.3"}}`)
		replace("applied", version)
	}
	publish("v1")
	old, _ := rt.snapshot(t.Context(), client)
	if old == nil {
		t.Fatal("设备映射加载失败")
	}
	closed := false
	rt.closeIdle = append(rt.closeIdle, func() { closed = true })
	old.exits["s1"] = func(ctx context.Context, packet []byte) []byte {
		publish("v2")
		return fixedAnswers("192.0.2.1", "")(ctx, packet)
	}
	if got := rt.query(t.Context(), client, packet); got != nil {
		t.Fatal("返回了旧配置的应答")
	}
	next, _ := rt.snapshot(t.Context(), client)
	if next == nil || next == old || !closed {
		t.Fatal("编辑后应重建出口连接池")
	}
	next.exits["s1"] = fixedAnswers("192.0.2.2", "")
	checkIP(t, rt.query(t.Context(), client, packet), "192.0.2.2")
	replace("dns.json", `{"clients":{"192.168.241.176":"global-unknown"}}`)
	if got := rt.query(t.Context(), client, packet); got != nil {
		t.Fatal("配置异常时复用了旧出口")
	}
}
