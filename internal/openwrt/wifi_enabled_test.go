package openwrt

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// 在 OpenWrt 上运行真实 ucode. UCI 配置和暂存区都在临时目录内, 无线重载由测试接管.
func isolatedWireless(t *testing.T, wireless string, reload func() error) *Client {
	t.Helper()
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	root := t.TempDir()
	dir := root + "/etc/config"
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"delta", "overlay"} {
		if err := os.Mkdir(dir+"/"+name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"wireless": wireless,
		"network":  "config interface 'cbw1234abcd'\n option device 'br-cbw1234abcd'\n option ipaddr '192.168.240.1'\n",
		"firewall": "config zone 'cbw1234abcd'\n option name 'cbw1234abcd'\n",
	} {
		if err := os.WriteFile(dir+"/"+name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	isolate := strings.NewReplacer(
		`"/etc/config/`, fmt.Sprintf(`%q + "/`, dir),
		"uci.cursor()", fmt.Sprintf("uci.cursor(%q, %q, %q)", dir, dir+"/delta", dir+"/overlay"),
		`require("ubus").connect(null, 1)`, "null",
	)
	c := testClient(t)
	c.wifiRoot = root
	c.run = func(cmd *exec.Cmd) error {
		if slices.Equal(cmd.Args, []string{"/usr/sbin/nft", "-n", "list", "chain", "inet", "fw4", "capybara_access"}) {
			_, err := fmt.Fprint(cmd.Stdout, `iifname "br-lan" return comment "cb-lan-inherit"`)
			return err
		}
		if slices.Equal(cmd.Args, []string{"/sbin/wifi", "reload"}) {
			return reload()
		}
		if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 {
			t.Fatal("unexpected wireless command")
		}
		script := isolate.Replace(cmd.Args[2])
		if strings.Contains(script, `"/etc/`) || strings.Contains(script, "uci.cursor()") {
			t.Fatal("expected isolated UCI paths")
		}
		var stderr bytes.Buffer
		cmd.Path, cmd.Args[2], cmd.Stderr = bin, script, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("ucode: %v %s", err, stderr.String())
		}
		return nil
	}
	return c
}

const testRadios = `
config wifi-device 'radio0'
    option band '2g'
config wifi-device 'radio1'
    option band '5g'
    option disabled '1'
config wifi-iface 'iot'
    option device 'radio0'
    option mode 'ap'
    option network 'lan'
    option ssid 'IoT'
    option encryption 'none'
`

func TestWiFiEnabledUCI(t *testing.T) {
	reloads, fail := 0, false
	c := isolatedWireless(t, testRadios, func() error {
		reloads++
		if fail {
			fail = false
			return errUnavailable
		}
		return nil
	})
	ctx := t.Context()
	input := exampleWiFi()
	input.Secondary, input.Disabled, input.Internet = "radio1", true, false
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	manager := &testWiFiManager{t: t, cancel: cancel, lan: &input.LAN, admin: &input.Admin}
	if err := c.applyWiFi(request, wifiChange{Add: &input}, manager); err != nil {
		t.Fatal(err)
	}

	// 双频增减, 启停和回滚后都沿用初始热点的统计身份.
	var trafficKey string
	check := func(off bool, secondary string, radioOff bool) WiFiRef {
		t.Helper()
		cfg, err := c.WiFi(ctx)
		if err != nil || len(cfg.Networks) != 2 || cfg.Networks[0].ID != "iot" || cfg.Networks[0].Disabled {
			t.Fatalf("networks: %+v err=%v", cfg, err)
		}
		n := cfg.Networks[1]
		key := cfg.Traffic[n.ID].Key
		if key == "" || (trafficKey != "" && key != trafficKey) {
			t.Fatalf("hotspot traffic key changed: %q -> %q", trafficKey, key)
		}
		trafficKey = key
		if len(cfg.Radios) != 2 || cfg.Radios[1].Disabled != radioOff || n.SSID != input.SSID || n.Radio != input.Radio || n.Secondary != secondary || n.Disabled != off ||
			n.Gateway != "192.168.240.1" || n.Internet || n.LAN || n.Admin || !n.CanChangeBands ||
			(off && (n.Connected == nil || *n.Connected != 0)) {
			t.Fatalf("unexpected WiFi: %+v", n)
		}
		return testWiFiRef(n)
	}
	ref := check(true, "radio1", true)
	if err := c.SetWiFiEnabled(ctx, ref, false); err != nil || reloads != 1 {
		t.Fatalf("idempotent disable: %v reloads=%d", err, reloads)
	}
	if err := c.SetWiFiBands(ctx, ref, []string{"radio0"}); err != nil {
		t.Fatal(err)
	}
	ref = check(true, "", true)
	if err := c.SetWiFiBands(ctx, ref, []string{"radio0", "radio1"}); err != nil {
		t.Fatal(err)
	}
	ref = check(true, "radio1", true)
	if err := c.SetWiFiEnabled(ctx, ref, true); err != nil {
		t.Fatal(err)
	}
	ref = check(false, "radio1", false)
	fail = true
	if err := c.SetWiFiEnabled(ctx, ref, false); err != errUnavailable {
		t.Fatalf("rollback: %v", err)
	}
	ref = check(false, "radio1", false)
	if err := c.SetWiFiEnabled(ctx, ref, false); err != nil {
		t.Fatal(err)
	}
	check(true, "radio1", false)
}

func TestWiFiEnabledUCISharedRadio(t *testing.T) {
	const blocked = `
config wifi-device 'radio2'
    option band '5g'
    option disabled '1'
config wifi-iface 'other'
    option device 'radio2'
    option mode 'sta'
config wifi-iface 'home'
    option device 'radio2'
    option mode 'ap'
    option ssid 'Home'
    option disabled '1'
`
	c := isolatedWireless(t, testRadios+blocked, func() error { t.Fatal("unexpected reload"); return nil })
	ref := WiFiRef{ID: "home", Radio: "radio2", SSID: "Home"}
	if err := c.SetWiFiEnabled(t.Context(), ref, true); err != ErrWiFiConflict {
		t.Fatalf("shared radio: %v", err)
	}
}

func TestWiFiEnabledUCISameName(t *testing.T) {
	const ap = `
config wifi-iface '%s'
    option device '%s'
    option mode 'ap'
    option network 'lan'
    option ssid 'Home'
    option encryption 'psk2'
    option key 'test-only'
`
	config := testRadios + fmt.Sprintf(ap, "low", "radio0") + fmt.Sprintf(ap, "high", "radio1")
	c := isolatedWireless(t, config, func() error { return nil })
	ref := WiFiRef{ID: "high", Radio: "radio1", SSID: "Home"}
	for _, enabled := range []bool{true, false} {
		if err := c.SetWiFiEnabled(t.Context(), ref, enabled); err != nil {
			t.Fatal(err)
		}
		cfg, err := c.WiFi(t.Context())
		if err != nil || len(cfg.Networks) != 3 || cfg.Networks[1].Disabled || cfg.Networks[2].Disabled == enabled {
			t.Fatalf("independent networks: %+v err=%v", cfg, err)
		}
	}
}
