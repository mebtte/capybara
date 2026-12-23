package openwrt

import (
	"strings"
	"testing"
)

func TestDeviceMeterParsing(t *testing.T) {
	for _, script := range []string{accessHook, wifiMeterNetHook} {
		if !strings.Contains(script, deviceMeterProgram) {
			t.Fatal("missing device refresh hook")
		}
	}
	const table = `table netdev capybara_device_traffic {
    chain cb_device_v1_0123456789abcdef0123456789abcdef {
    }
    set internet_up {
        type ether_addr
        elements = { 02:11:22:33:44:55 counter packets 4 bytes 300 expires 170328s,
                     02:11:22:33:44:56 counter packets 2 bytes 200 expires 15s }
    }
    set internet_down {
        type ether_addr
        elements = { 02:11:22:33:44:55 counter packets 3 bytes 123456 }
    }
    set lan_up {
        type ether_addr
        elements = { 02:11:22:33:44:55 counter packets 1 bytes 64 expires 172799s }
    }
    set lan_down {
        type ether_addr
    }
    chain up_0 {
        type filter hook ingress device "lan1" priority -316; policy accept;
        ip daddr @lan4 update @lan_up { ether saddr counter } return
        ether type { 0x0800, 0x86dd } update @internet_up { ether saddr counter } return
    }
    chain down_0 {
        type filter hook egress device "lan1" priority -316; policy accept;
        ip saddr @lan4 update @lan_down { ether daddr counter } return
        ether type { 0x0800, 0x86dd } update @internet_down { ether daddr counter } return
    }
}`
	m, err := parseDeviceMeter(table)
	a, b := m.Rows["02:11:22:33:44:55"], m.Rows["02:11:22:33:44:56"]
	if err != nil || len(m.Rows) != 2 || a.Internet.Upload != 300 || a.Internet.Download != 123456 ||
		a.LAN.Upload != 64 || a.LAN.Download != 0 || b.Internet.Upload != 200 {
		t.Fatal(m, err)
	}
	for _, bad := range []string{
		strings.Replace(table, "set lan_down", "set other", -1),
		strings.Replace(table, "bytes 300", "bytes 18446744073709551616", 1),
		strings.Replace(table, "bytes 300", "bytes malformed", 1),
		strings.Replace(table, "02:11:22:33:44:56", "02:11:22:33:44:55", 1),
		strings.Replace(table, "egress", "ingress", 1),
		strings.Replace(table, "device \"lan1\"", "device \"lan2\"", 1),
		strings.Replace(table, "cb_device_v1", "foreign", 1),
		table[:len(table)-1],
	} {
		if _, err := parseDeviceMeter(bad); err == nil {
			t.Fatal("invalid table", bad)
		}
	}
}
