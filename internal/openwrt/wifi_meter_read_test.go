package openwrt

import (
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func isWiFiMeterRead(cmd *exec.Cmd) bool {
	return cmd.Stdin == nil && slices.Equal(cmd.Args, []string{"/usr/sbin/nft", "-n", "list", "table", "netdev", "capybara_wifi_traffic"})
}

const testMeterEpoch = "0123456789abcdef0123456789abcdef"

func wifiMeterFixture(index int, device string) string {
	return fmt.Sprintf(`
	counter internet_up_%[1]d {
		packets 1 bytes 18446744073709551615
	}

	counter internet_down_%[1]d {
		packets 2 bytes 100
	}

	counter lan_up_%[1]d {
		packets 3 bytes 200
	}

	counter lan_down_%[1]d {
		packets 0 bytes 0
	}

	chain up_%[1]d {
		type filter hook ingress device "%[2]s" priority -315; policy accept;
		ip daddr != @lan4 counter name "internet_up_%[1]d" return
		ip6 daddr != @lan6 counter name "internet_up_%[1]d" return
		counter name "lan_up_%[1]d"
	}

	chain down_%[1]d {
		type filter hook egress device "%[2]s" priority -315; policy accept;
		ip saddr != @lan4 counter name "internet_down_%[1]d" return
		ip6 saddr != @lan6 counter name "internet_down_%[1]d" return
		counter name "lan_down_%[1]d"
	}
`, index, device)
}

func TestWiFiMeterRead(t *testing.T) {
	c := testClient(t)
	c.wifiRoot = t.TempDir()
	wifiTrafficFiles(t, c)
	const snapshot = `{"radios":[],"networks":[{"id":"home","radio":"r0","secondary":"r1"}],
		"runtime":{"home":{"r0":{"status":"ENABLED","ifname":"test-low"},"r1":{"status":"ENABLED","ifname":"test-high"}}}}`
	calls := 0
	low, high := wifiMeterFixture(11, "test-low"), wifiMeterFixture(12, "test-high")
	table := "table netdev capybara_wifi_traffic {\n chain cb_wifi_v1_" + testMeterEpoch + " {\n }\n" + low + high + "}\n"
	rebuild := false
	c.run = func(cmd *exec.Cmd) error {
		body := snapshot
		if isWiFiMeterRead(cmd) {
			calls++
			body = table
			if rebuild {
				if err := os.WriteFile(filepath.Join(c.wifiRoot, "sys/class/net/test-low/ifindex"), []byte("13"), 0600); err != nil {
					t.Fatal(err)
				}
			}
		} else if cmd.Path != "/usr/bin/ucode" {
			t.Fatal(cmd.Args)
		}
		_, err := io.WriteString(cmd.Stdout, body)
		return err
	}
	check := func(quick bool, bands, classes int) {
		t.Helper()
		before := calls
		cfg, err := c.readWiFi(t.Context(), quick)
		s := cfg.Traffic["home"]
		if err != nil || calls != before+1 || len(s.Bands) != bands || len(s.Internet) != classes || len(s.LAN) != classes {
			t.Fatalf("sample: %+v, calls=%d, err=%v", s, calls-before, err)
		}
		if classes > 0 {
			want := WANObservation{Device: "test-high", IfIndex: 12, BootID: testBootID + ":" + testMeterEpoch, Up: true,
				Traffic: Traffic{Upload: math.MaxUint64, Download: 100}}
			if s.Internet["r1"] != want || s.Bands["r1"].BootID != testBootID {
				t.Fatal(s)
			}
			want.Traffic = Traffic{Upload: 200}
			if s.LAN["r1"] != want {
				t.Fatal(s)
			}
		}
	}
	check(false, 2, 2)
	check(true, 2, 2)
	original := table
	// 一侧缺数, 计数溢出或挂钩错位时, 保留另一侧的分类读数及两个频段的接口总量.
	for _, change := range [][2]string{
		{"counter lan_down_11 {", "counter old_lan_down_11 {"},
		{"18446744073709551615", "18446744073709551616"},
		{"ingress", "egress"}, {"test-low", "test-other"},
		{"chain down_11", "chain down_13"},
		{`counter name "internet_up_11"`, `counter name "internet_up_111"`},
	} {
		table = strings.Replace(original, change[0], change[1], 1)
		check(false, 2, 1)
	}
	for _, change := range [][2]string{
		{"netdev", "inet"}, {testMeterEpoch, "unknown"},
		{"chain cb_wifi_v1_", "chain cb_wifi_v1_" + testMeterEpoch + " { }\nchain cb_wifi_v1_"},
		{low, low + low},
	} {
		table = strings.Replace(original, change[0], change[1], 1)
		check(true, 2, 0)
	}
	// 读 nft 期间同名接口重建, 两类来源一并丢弃该接口.
	table, rebuild = original, true
	check(true, 1, 1)
}
