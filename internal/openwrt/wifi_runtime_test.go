package openwrt

import (
	"encoding/json"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestWiFiBandRuntime(t *testing.T) {
	up, down := true, false
	for _, tc := range []struct {
		sample        wifiBandSample
		state, reason string
	}{
		{wifiBandSample{Up: &up, Status: "ENABLED"}, "running", ""},
		{wifiBandSample{Up: &down, Pending: true, Status: "DISABLED"}, "starting", ""},
		{wifiBandSample{Status: "ACS"}, "starting", ""},
		{wifiBandSample{Status: "HT_SCAN"}, "starting", ""},
		{wifiBandSample{Pending: true, Status: "DFS"}, "dfs", ""},
		{wifiBandSample{Status: "ENABLED", CAC: true}, "dfs", ""},
		{wifiBandSample{Pending: true, SetupFailed: true}, "failed", "setup_failed"},
		{wifiBandSample{Up: &down}, "failed", "radio_down"},
		{wifiBandSample{Up: &up, Missing: true}, "failed", "ap_missing"},
		{wifiBandSample{Status: "DISABLED"}, "failed", "ap_disabled"},
		{wifiBandSample{Status: "ENABLED", Mismatch: true}, "unknown", "config_changed"},
		{wifiBandSample{Up: &up}, "unknown", "unavailable"},
		{wifiBandSample{}, "unknown", "unavailable"},
	} {
		state, reason := tc.sample.classify()
		if state != tc.state || reason != tc.reason {
			t.Errorf("%+v: got %s/%s, want %s/%s", tc.sample, state, reason, tc.state, tc.reason)
		}
	}
}

func TestWiFiRuntimePerRadio(t *testing.T) {
	var n WiFiNetwork
	n.Radio, n.Secondary = "high", "low"
	samples := map[string]wifiBandSample{"low": {Status: "ENABLED"}}
	n.setRuntime(t.Context(), samples)
	if !slices.Equal(n.Runtime, []WiFiBandRuntime{{"high", "unknown", "unavailable"}, {"low", "running", ""}}) {
		t.Fatalf("incomplete snapshot: %+v", n.Runtime)
	}
	n.Disabled = true
	n.setRuntime(t.Context(), samples)
	if !slices.Equal(n.Runtime, []WiFiBandRuntime{{"high", "disabled", ""}, {"low", "disabled", ""}}) {
		t.Fatalf("disabled: %+v", n.Runtime)
	}
}

// 在独立 UCI 目录运行实际读取脚本. 计数接口失效时仍应逐个读取热点状态.
const runtimeBus = `
let mockBus = {
    call: function(obj, method, args) {
        if (obj === "network.wireless") return {
            radio0: {up:true, interfaces:[
                {section:"guest",ifname:"test-guest",config:{mode:"ap",ssid:"Guest"}},
                {section:"low",ifname:"test-low",config:{mode:"ap",ssid:"Home"}}
            ]},
            radio1: {up:true, pending:true, interfaces:[
                {section:"high",ifname:"test-high",config:{mode:"ap",ssid:"Home"}}
            ]}
        };
        if (method === "get_status") {
            if (obj === "hostapd.test-low") return {status:"ENABLED",ssid:"Home",key:"sensitive"};
            if (obj === "hostapd.test-high") return {status:"ENABLED",ssid:"Home",dfs:{cac_active:true}};
            if (obj === "hostapd.test-guest") return {status:"ENABLED",ssid:"Stale"};
        }
        if (method === "get_clients" && obj === "hostapd.test-low") die("count unavailable");
        return null;
    }
};
`

func TestWiFiRuntimeUCI(t *testing.T) {
	c := isolatedWireless(t, strings.Replace(radioConfig, "option disabled '1'", "", 1), func() error {
		t.Fatal("unexpected wireless reload")
		return nil
	})
	wifiTrafficFiles(t, c)
	run, bus := c.run, runtimeBus
	c.run = func(cmd *exec.Cmd) error {
		if isWiFiMeterRead(cmd) {
			return errUnavailable
		}
		if cmd.Path == "/usr/bin/ucode" {
			cmd.Args[2] = bus + strings.ReplaceAll(cmd.Args[2], `require("ubus").connect(null, 1)`, "mockBus")
		}
		return run(cmd)
	}
	check := func(high WiFiBandRuntime) {
		t.Helper()
		cfg, err := c.WiFi(t.Context())
		if err != nil || len(cfg.Networks) != 2 {
			t.Fatalf("WiFi: %+v err=%v", cfg, err)
		}
		home, guest := cfg.Networks[0], cfg.Networks[1]
		if home.Connected != nil || !slices.Equal(home.Runtime, []WiFiBandRuntime{{"radio0", "running", ""}, high}) ||
			!slices.Equal(guest.Runtime, []WiFiBandRuntime{{"radio0", "unknown", "config_changed"}}) {
			t.Fatalf("runtime: %+v", cfg.Networks)
		}
		// 关联表暂时不可用时, 仍可读取通过接口和 SSID 核对的在线频段.
		readings := cfg.Traffic[home.ID].Bands
		if !readings["radio0"].Up || readings["radio1"].Up != (high.State == "running") ||
			len(cfg.Traffic[guest.ID].Bands) != 0 {
			t.Fatalf("WiFi traffic: %+v", cfg.Traffic)
		}
		quick, err := c.WiFiTraffic(t.Context())
		if err != nil || quick.Traffic[home.ID].Key != cfg.Traffic[home.ID].Key ||
			!maps.Equal(quick.Traffic[home.ID].Bands, readings) {
			t.Fatalf("scheduled WiFi traffic: %+v, %v", quick.Traffic, err)
		}
		data, err := json.Marshal(cfg)
		if err != nil || strings.Contains(string(data), "sensitive") || strings.Contains(string(data), "test-") {
			t.Fatalf("unexpected fields: %s %v", data, err)
		}
	}
	check(WiFiBandRuntime{"radio1", "dfs", ""})
	bus = strings.Replace(runtimeBus, "pending:true", "pending:true, retry_setup_failed:true", 1)
	check(WiFiBandRuntime{"radio1", "failed", "setup_failed"})
	bus = strings.Replace(runtimeBus, "pending:true", "pending:false", 1)
	bus = strings.Replace(bus, "cac_active:true", "cac_active:false", 1)
	check(WiFiBandRuntime{"radio1", "running", ""})
}
