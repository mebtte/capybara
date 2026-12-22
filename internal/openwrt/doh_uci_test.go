package openwrt

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/doh"
)

// 真实 UCI 只写入临时目录. 两个编辑器共享 DHCP 包, 主机名和分域规则可以独立更新.
func TestDoHUCI(t *testing.T) {
	c, dir, _ := isolatedHostnameUCI(t)
	path := dir + "/dhcp"
	save := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	base := "config dnsmasq\n option resolvfile '/tmp/resolv.conf.d/resolv.conf.auto'\n list server '1.1.1.1'\n list server '/private/192.168.0.7'\n option strictorder '1'\nconfig host 'machine'\n option name 'router'\n"
	save(base)
	read := func() dohUpstream {
		t.Helper()
		u, err := c.dohDNS(t.Context(), struct{}{})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	original := read()
	if !original.supported() || len(original.Server) != 1 || original.Server[0] != "1.1.1.1" {
		t.Fatal(original)
	}
	save(strings.Replace(base, "'router'", "'updated'", 1))
	change := func(from, to dohUpstream) error {
		_, err := c.dohDNS(t.Context(), map[string]dohUpstream{"before": from, "next": to})
		return err
	}
	for _, mode := range []string{"auto", "ordered", "parallel"} {
		next := original.encrypted(mode)
		if err := change(original, next); err != nil || !reflect.DeepEqual(next, read()) {
			t.Fatalf("%v %+v", err, read())
		}
		if err := change(original, next); !errors.Is(err, doh.ErrChanged) {
			t.Fatal(err)
		}
		if err := change(next, original); err != nil || !reflect.DeepEqual(original, read()) {
			t.Fatalf("%v %+v", err, read())
		}
	}
	body, _ := os.ReadFile(path)
	if !strings.Contains(string(body), "/private/192.168.0.7") || !strings.Contains(string(body), "updated") {
		t.Fatal(string(body))
	}
	save(base + "config dnsmasq 'other'\n")
	if _, err := c.dohDNS(t.Context(), struct{}{}); !errors.Is(err, doh.ErrConflict) {
		t.Fatal(err)
	}
	save(base)
	if err := os.WriteFile(dir+"/delta/dhcp", []byte("dhcp.machine.name='pending'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := change(original, original.encrypted("auto")); !errors.Is(err, doh.ErrPending) {
		t.Fatal(err)
	}
}
