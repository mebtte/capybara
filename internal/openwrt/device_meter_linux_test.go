package openwrt

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// 隔离网桥上的原始帧带有明确的源和目的 MAC, 同时覆盖 IPv4 和 IPv6 对端.
func sendDeviceFrames(t *testing.T, peer string) {
	dev, err := net.InterfaceByName("br-test")
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	addr := &syscall.SockaddrLinklayer{Ifindex: dev.Index, Protocol: 8}
	for _, ip := range strings.Split(peer, ",") {
		frame := make([]byte, 64)
		copy(frame, []byte{2, 17, 34, 51, 68, 85, 2, 17, 34, 51, 68, 85, 8, 0, 69, 0, 0, 50})
		if v4 := net.ParseIP(ip).To4(); v4 != nil {
			copy(frame[26:], v4)
			copy(frame[30:], v4)
		} else {
			addr.Protocol = 0xdd86
			frame[12], frame[13], frame[14] = 134, 221, 96
			copy(frame[22:], net.ParseIP(ip))
			copy(frame[38:], net.ParseIP(ip))
		}
		if err := syscall.Sendto(fd, frame, 0, addr); err != nil {
			t.Fatal(err)
		}
	}
}

// 在独立网络命名空间中验证内核挂钩, 出口计数和重复加载. 只替换端口和地址现场, 保留真实 nft 语法.
func TestDeviceMeterKernel(t *testing.T) {
	if peer := os.Getenv("CB_TEST_PEER"); peer != "" {
		sendDeviceFrames(t, peer)
		return
	}
	if _, err := exec.LookPath("nft"); err != nil || os.Geteuid() != 0 {
		t.Skip("requires OpenWrt nft and root")
	}
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires ucode")
	}
	const fixture = `{call:function() { return {interface:[
    {interface:"wan",device:"eth1",up:true,"ipv4-address":[{address:"198.51.100.1",mask:24}]},
    {interface:"lan",device:"br-lan",proto:"static",up:true,"ipv6-prefix-assignment":[{address:"2001:db8:1::",mask:64}]}
]}; }}`
	dir := t.TempDir()
	script := strings.NewReplacer(
		`require("ubus").connect(null, 1)`, fixture,
		`require("uci").cursor()`, `{load:function(){return true;}, "foreach":function(){}}`,
		"/var/run/capybara-device-traffic.lock", "test.lock", "/sys/class/net/", "sys/",
	).Replace(deviceMeterProgram)
	if strings.Contains(script, "/var/run/") || strings.Contains(script, `require("ubus")`) || strings.Contains(script, `require("uci")`) {
		t.Fatal("missing isolation")
	}
	if err := os.WriteFile(filepath.Join(dir, "device.uc"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	const exercise = `
mkdir -p sys/br-lan/brif/br-test sys/br-lan/brif/eth1
echo 1 >sys/br-lan/flags
echo 1 >sys/br-lan/type
ip link add br-test type bridge
ip link set br-test up
nft add table netdev capybara_device_traffic
if ucode device.uc; then exit 2; fi
nft delete table netdev capybara_device_traffic
dump() { nft -n list table netdev capybara_device_traffic; echo ===; }
ucode device.uc
CB_TEST_PEER=198.51.100.1,2001:db8:1::2 "$1" -test.run '^TestDeviceMeterKernel$' >/dev/null
dump
CB_TEST_PEER=198.51.100.2,2001:db8:2::2 "$1" -test.run '^TestDeviceMeterKernel$' >/dev/null
dump
ucode device.uc
dump
`
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-ec", exercise, "test", bin)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	out, err := cmd.CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
		t.Skip("requires network namespaces")
	}
	tables := strings.Split(string(out), "===\n")
	if err != nil || len(tables) != 4 {
		t.Fatalf("nft: %v\n%s", err, out)
	}
	const mac = "02:11:22:33:44:55"
	var prev DeviceMeter
	for i, table := range tables[:3] {
		sample, err := parseDeviceMeter(table)
		row := sample.Rows[mac]
		if err != nil || row.LAN.Download != 128 ||
			i == 0 && row.Internet != (Traffic{}) || i > 0 && row.Internet.Download != 128 ||
			i == 2 && (sample.Epoch != prev.Epoch || row != prev.Rows[mac]) {
			t.Fatalf("%d: %+v, %v\n%s", i, sample, err, table)
		}
		prev = sample
	}
}
