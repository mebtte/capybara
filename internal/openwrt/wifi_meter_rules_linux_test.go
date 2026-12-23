package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// 仅替换 netifd 现场和锁文件. 子进程独占网络命名空间, 计数使用真实 nft 及内核回环流量.
func TestWiFiMeterRulesKernel(t *testing.T) {
	if _, err := exec.LookPath("nft"); err != nil || os.Geteuid() != 0 {
		t.Skip("requires OpenWrt nft and root")
	}
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires ucode")
	}
	const fixture = `
let aps = meterAPs({r0:{interfaces:[
    {ifname:"phy0-ap0", config:{mode:"ap"}},
    {ifname:"phy0-sta0", config:{mode:"sta"}}
]}}, name => name === "phy0-ap0" ? 1 : 2);
let devs = aps.devices;
if (length(keys(devs)) !== 1 || devs[1] !== "phy0-ap0") exit(1);
devs[1] = "lo";
if (getenv("REBUILD")) devs = {"2":"lo"};
if (getenv("EMPTY") || getenv("PENDING")) devs = {};
let state = {devices:devs, pending:!!getenv("PENDING"), networks:meterNetworks([
    {interface:"wan", up:true, "ipv4-address":[{address:"198.51.100.1",mask:24}]},
    {interface:"lan", up:true, "ipv4-address":[{address:"192.168.1.1",mask:24}],
        "ipv6-prefix-assignment":[{address:"2001:db8:1::",mask:64}]}
], {})};
`
	dir := t.TempDir()
	script := strings.NewReplacer("let state = meterState();", fixture, "/var/run/capybara-wifi-traffic.lock", "test.lock").Replace(wifiMeterProgram)
	if strings.Contains(script, "let state = meterState();") || strings.Contains(script, "/var/run/") {
		t.Fatal("missing isolation")
	}
	if err := os.WriteFile(filepath.Join(dir, "meter.uc"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	const exercise = `
ip link set lo up
ip addr add 198.51.100.1/32 dev lo
ip addr add 198.51.100.2/32 dev lo
ip -6 addr add 2001:db8:1::2/128 dev lo nodad
ip -6 addr add 2001:db8:2::2/128 dev lo nodad
nft add table netdev capybara_wifi_traffic
if ucode meter.uc; then exit 2; fi
nft delete table netdev capybara_wifi_traffic
dump() {
    nft -n list table netdev capybara_wifi_traffic
    echo ===
}
ucode meter.uc
ping -n -c 1 -w 2 198.51.100.1 >/dev/null
ping -6 -n -c 1 -w 2 2001:db8:1::2 >/dev/null
dump
ping -n -c 1 -w 2 198.51.100.2 >/dev/null
ping -6 -n -c 1 -w 2 2001:db8:2::2 >/dev/null
dump
PENDING=1 ucode meter.uc
ucode meter.uc & first=$!
ucode meter.uc
wait "$first"
dump
REBUILD=1 ucode meter.uc
dump
EMPTY=1 ucode meter.uc
EMPTY=1 ucode meter.uc
test -z "$(nft list tables netdev)"
`
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-ec", exercise)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	out, err := cmd.CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
		t.Skip("requires network namespaces")
	}
	tables := strings.Split(string(out), "===\n")
	if err != nil || len(tables) != 5 {
		t.Fatalf("nft: %v\n%s", err, out)
	}
	local, all := parseWiFiMeter(tables[0]), parseWiFiMeter(tables[1])
	repeated, rebuilt := parseWiFiMeter(tables[2]), parseWiFiMeter(tables[3])
	if all.epoch == "" || all.epoch != local.epoch || all.epoch != repeated.epoch || all.epoch != rebuilt.epoch {
		t.Fatalf("epoch changed: %s", out)
	}
	for _, dir := range []string{"up", "down"} {
		id := dir + "_1"
		before, after := local.directions[id], all.directions[id]
		if before.device != "lo" || before.lan == 0 || before.internet != 0 ||
			after.internet == 0 || after.lan != before.lan || repeated.directions[id] != after ||
			rebuilt.directions[id].device != "" || rebuilt.directions[dir+"_2"] != (wifiMeterDirection{device: "lo"}) {
			t.Fatalf("incorrect %s counters: %s", dir, out)
		}
	}
}
