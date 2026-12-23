package openwrt

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func wifiTrafficFiles(t *testing.T, c *Client) {
	t.Helper()
	for name, data := range map[string]string{
		"proc/sys/kernel/random/boot_id":   testBootID + "\n",
		"sys/class/net/test-low/ifindex":   "11\n",
		"sys/class/net/test-high/ifindex":  "12\n",
		"sys/class/net/test-guest/ifindex": "13\n",
		"proc/net/dev": `    br-lan: 900 1 2 3 4 5 6 7 800 9 10 11 12 13 14 15
  test-low: 4294967297 1 2 3 4 5 6 7 512 9 10 11 12 13 14 15
 test-high: 0 1 2 3 4 5 6 7 0 9 10 11 12 13 14 15
test-guest: 99 1 2 3 4 5 6 7 1024 9 10 11 12 13 14 15
`,
	} {
		path := filepath.Join(c.wifiRoot, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWiFiTrafficRead(t *testing.T) {
	c := testClient(t)
	c.wifiRoot = t.TempDir()
	wifiTrafficFiles(t, c)
	const snapshot = `{"radios":[],"networks":[
		{"id":"home","radio":"r0","secondary":"r1","ssid":"Home"},
		{"id":"guest","radio":"r0","ssid":"Home"},
		{"id":"off","radio":"r0","disabled":true}],
		"identities":{"home":{"group":"internal-tag"},"guest":{"sections":"guest"}},
		"runtime":{"home":{"r0":{"status":"ENABLED","ifname":"test-low"},"r1":{"status":"ENABLED","ifname":"test-high"}},
			"guest":{"r0":{"status":"ENABLED","ifname":"test-guest"}}}}`
	script := wifiReadCode
	c.run = func(cmd *exec.Cmd) error {
		if isWiFiMeterRead(cmd) {
			return errUnavailable
		}
		if cmd.Path != "/usr/bin/ucode" || cmd.Args[2] != script {
			t.Fatal("unexpected WiFi query")
		}
		_, err := io.WriteString(cmd.Stdout, snapshot)
		return err
	}
	cfg, err := c.WiFi(t.Context())
	if err != nil || len(cfg.Traffic) != 3 {
		t.Fatal(cfg, err)
	}
	home, guest, off := cfg.Traffic["home"], cfg.Traffic["guest"], cfg.Traffic["off"]
	want := WANObservation{Up: true, Device: "test-low", BootID: testBootID, IfIndex: 11,
		Traffic: Traffic{Upload: 4294967297, Download: 512}}
	if home.Bands["r0"] != want || !home.Bands["r1"].Up || home.Bands["r1"].Traffic != (Traffic{}) ||
		guest.Bands["r0"].Traffic != (Traffic{Upload: 99, Download: 1024}) || guest.Key == home.Key ||
		len(home.Key) != 64 || off.Key == "" || off.Bands == nil || len(off.Bands) != 0 ||
		len(home.Internet) != 0 || len(home.LAN) != 0 {
		t.Fatalf("unexpected AP counters: %+v", cfg.Traffic)
	}
	data, err := json.Marshal(cfg)
	if err != nil || strings.Contains(string(data), "test-") || strings.Contains(string(data), home.Key) ||
		strings.Contains(string(data), "internal-tag") || strings.Contains(string(data), testBootID) {
		t.Fatalf("unexpected published fields: %s %v", data, err)
	}
	script = wifiTrafficReadCode
	sample, err := c.WiFiTraffic(t.Context())
	if err != nil || !reflect.DeepEqual(cfg.Traffic, sample.Traffic) {
		t.Fatalf("scheduled observation: %+v %v", sample.Traffic, err)
	}
}

func TestWiFiTrafficIdentity(t *testing.T) {
	cfg := wifiSnapshot{WiFiConfig: WiFiConfig{Networks: []WiFiNetwork{{ID: "cfg1"}}},
		Identities: map[string]wifiTrafficIdentity{"cfg1": {Group: "dual", Sections: "low+high"}}}
	cfg.initTraffic()
	initial := cfg.Traffic["cfg1"].Key
	cfg.Networks[0] = WiFiNetwork{ID: "cfg2", SSID: "renamed", Disabled: true}
	cfg.Identities = map[string]wifiTrafficIdentity{"cfg2": {Group: "dual", Sections: "high"}}
	cfg.initTraffic()
	if cfg.Traffic["cfg2"].Key != initial {
		t.Fatal("managed WiFi identity changed with section, power or SSID")
	}
	cfg.Networks = append(cfg.Networks, WiFiNetwork{ID: "cfg3"})
	for _, sections := range []string{"low", "high"} {
		cfg.Identities["cfg3"] = wifiTrafficIdentity{Group: "dual", Sections: sections}
		cfg.initTraffic()
		a, b := cfg.Traffic["cfg2"].Key, cfg.Traffic["cfg3"].Key
		if a == initial || b == initial || a == b {
			t.Fatal("ambiguous group shared a traffic identity")
		}
	}
}

// 两次核对 ifindex 之间模拟同名接口重建.
type wifiRebuiltFS struct{ fstest.MapFS }

func (root wifiRebuiltFS) ReadFile(name string) ([]byte, error) {
	if name == "proc/net/dev" {
		root.MapFS["sys/class/net/ap1/ifindex"].Data = []byte("20")
	}
	return root.MapFS.ReadFile(name)
}

func TestWiFiTrafficUnavailable(t *testing.T) {
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		if !isWiFiMeterRead(cmd) {
			t.Fatal("unexpected meter command", cmd.Args)
		}
		return errUnavailable
	}
	root := fstest.MapFS{
		"proc/sys/kernel/random/boot_id": {Data: []byte(testBootID)},
		"sys/class/net/ap0/ifindex":      {Data: []byte("10")},
		"sys/class/net/ap1/ifindex":      {Data: []byte("11")},
		"proc/net/dev":                   {Data: []byte("ap0: 20 1 2 3 4 5 6 7 30 9 10 11 12 13 14 15\nap1: 30 1 2 3 4 5 6 7 50 9 10 11 12 13 14 15\n")},
	}
	cfg := wifiSnapshot{WiFiConfig: WiFiConfig{Networks: []WiFiNetwork{{ID: "home", Radio: "r0", Secondary: "r1"}}},
		Runtime: map[string]map[string]wifiBandSample{"home": {
			"r0": {Status: "ENABLED", Ifname: "ap0"}, "r1": {Status: "ENABLED", Ifname: "ap1"},
		}}}
	n, runtime := &cfg.Networks[0], cfg.Runtime["home"]
	n.setRuntime(t.Context(), runtime)
	cfg.sampleTraffic(t.Context(), c, wifiRebuiltFS{root})
	before := cfg.Traffic["home"]
	if len(before.Bands) != 1 || !before.Bands["r0"].Up {
		t.Fatal("recreated interface", before)
	}
	cfg.sampleTraffic(t.Context(), c, root)
	if cfg.Traffic["home"].Bands["r1"].IfIndex != 20 {
		t.Fatal("new interface not observed")
	}
	for _, sample := range []wifiBandSample{
		{Ifname: "ap1", Status: "ENABLED", Mismatch: true}, {Ifname: "ap1", Status: "ENABLED", Pending: true},
		{Ifname: "../ap1", Status: "ENABLED"}, {Ifname: "ap1", Status: "DFS"}, {},
	} {
		runtime["r1"] = sample
		n.setRuntime(t.Context(), runtime)
		cfg.sampleTraffic(t.Context(), c, root)
		if got := cfg.Traffic["home"]; len(got.Bands) != 1 || !got.Bands["r0"].Up || got.Key != before.Key {
			t.Fatalf("missing or stale AP: %+v", got)
		}
	}
	runtime["r1"] = runtime["r0"]
	n.setRuntime(t.Context(), runtime)
	cfg.sampleTraffic(t.Context(), c, root)
	if len(cfg.Traffic["home"].Bands) != 0 {
		t.Fatal("ambiguous AP counted")
	}
	runtime["r1"] = wifiBandSample{}
	n.setRuntime(t.Context(), runtime)
	root["proc/net/dev"].Data = []byte("ap0: invalid\n")
	cfg.sampleTraffic(t.Context(), c, root)
	if got := cfg.Traffic["home"]; got.Key != before.Key || len(got.Bands) != 0 {
		t.Fatal("malformed counters", got)
	}
}
