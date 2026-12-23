package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 所有命令仅进入独立网络命名空间, 无法隔离时跳过. 使用测试私有地址和受管测试目录.
func platformNetTest(t *testing.T, dir, cmd string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	proc := exec.CommandContext(ctx, "/bin/sh", "-ec", cmd)
	proc.Dir = dir
	proc.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	out, err := proc.CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
		t.Skip("requires network namespaces")
	}
	if err != nil {
		t.Fatalf("isolation: %s %v", out, err)
	}
	if len(out) > 0 {
		t.Log(string(out))
	}
}

func TestPlatformReload(t *testing.T) {
	core := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if core == "" {
		t.Skip("requires a verified local Mihomo package")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "data")
	if err := directory(home); err != nil {
		t.Fatal(err)
	}
	if err := seedRules(home); err != nil {
		t.Fatal(err)
	}
	secret := "test-controller"
	c := Config{Secret: secret, Enabled: true, Version: recommended, Groups: []Group{{ID: "g0123456789abcdef", Name: "test", Strategy: "fallback"}}}
	data, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["rules"] = []string{"SUB-RULE,(SRC-IP-CIDR,192.168.1.2/32),smart-g0123456789abcdef", "SUB-RULE,(SRC-IP-CIDR,2001:db8::12/128),global-g0123456789abcdef", "MATCH,REJECT"}
	data, _ = json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(core, filepath.Join(dir, "mihomo")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "reload.uc"), []byte(script("controller.uc")+`if (!reloadCore("test-controller")) die("reload failed");`), 0600); err != nil {
		t.Fatal(err)
	}
	platformNetTest(t, dir, `
ip link set lo up
./mihomo -d "$PWD/data" -f "$PWD/config.json" &
pid=$!
trap 'kill "$pid" 2>/dev/null || :' EXIT
sleep 1
ucode reload.uc
`)
}

func TestPlatformNetfilter(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	dir := t.TempDir()
	data := strings.ReplaceAll(networkProgram(), runDir, dir) + sampleProxySources
	data += `
let ports = ["br-lan"], wan = ["eth1"];
sources.relay=true;
applyBatch(ports,sources,true,true,wan);
if (index(query("/usr/sbin/nft list chain inet capybara_proxy select_device"), "reject") >= 0) exit(5);
applyBatch(ports,sources,false,true,wan);
let chain = query("/usr/sbin/nft list chain inet capybara_proxy select_device");
if (index(chain, "fib daddr type local") < 0 || index(chain,"fe80::12") < 0) exit(7);
if (index(chain, "reject with icmpx") < index(chain, "meta mark set") || index(substr(chain,index(chain, "reject with icmpx")), "drop") < 0) exit(6);
applyBatch(ports,sources,false,true,wan);
if (index(query("/usr/sbin/nft list table inet capybara_proxy"), "chain cb_proxy_v1 ") < 0) exit(2);
if (system("nft flush chain inet fw4 input") != 0) exit(1);
applyBatch(ports,sources,false,true,wan);
applyBatch([], {macs:[]}, false,false,[]);
applyBatch([], {macs:[]}, false,false,[]);
if (index(query("/usr/sbin/nft list tables"), "capybara_proxy") >= 0) exit(3);
if (index(query("/usr/sbin/nft list chain inet fw4 input"), inputComment) >= 0) exit(4);
`
	// 部分测试镜像未安装 kmod-nft-tproxy, 仍覆盖表所有权, 重放和清理.
	if !exists("/sys/module/nft_tproxy") {
		t.Log("nft_tproxy absent, checking surrounding rules with counters")
		data = strings.ReplaceAll(data, "tproxy ' + family + ' to :19092", "counter")
	}
	if err := os.WriteFile(filepath.Join(dir, "test.uc"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	platformNetTest(t, dir, `
ip link set lo up
nft add table inet fw4
nft add chain inet fw4 input
ucode test.uc
`)
}

func TestPlatformPolicyRoutes(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	dir := t.TempDir()
	testPlatformIP(t, dir)
	data := strings.ReplaceAll(networkProgram(), runDir, dir)
	data = strings.ReplaceAll(data, "/sbin/ip", "./ip") + `
proxyRoutes(true);
proxyRoutes(true);
proxyRoutes(false);
proxyRoutes(false);
`
	if err := os.WriteFile(filepath.Join(dir, "test.uc"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	platformNetTest(t, dir, "ip link set lo up\nucode test.uc")
}

// 单独验证 netifd 的多出口选择. PPP 优先使用三层设备, 链路本地地址按出口区分.
func TestPlatformNodeDNSWAN(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	program := script("devices.uc") + `
let cfg = {foreach:function(pkg, kind, fn) {
    if (kind === "zone") fn({name:"wan",network:["fiber","backup"]});
}};
let nets = [
    {interface:"lan",device:"br-lan",up:true,"dns-server":["192.168.1.1"]},
    {interface:"fiber",device:"eth1",l3_device:"pppoe-fiber",up:true,
        "dns-server":["192.0.2.53","invalid","2001:0db8::53","fe80::1"]},
    {interface:"backup",device:"eth2",up:false,"dns-server":["192.0.2.54"]},
    {interface:"wan6",device:"eth3",up:true,"dns-server":["2001:db8::53","fe80::1"]},
    {interface:"mobile",device:"wwan0",up:true,route:[{mask:0}],"dns-server":["192.0.2.53","192.0.2.55"]},
    {interface:"wan_local",device:"lo",up:true,"dns-server":["192.0.2.56"]},
    {interface:"wan_missing",up:true,"dns-server":["192.0.2.57"]}
];
let wan = proxyDevices(cfg,nets).wan;
if (length(wanDNS(nets, []))) die("unexpected DNS without any uplink");
print(join(",",wanDNS(nets,wan)));
`
	cmd := exec.CommandContext(t.Context(), "ucode", "-")
	cmd.Stdin = strings.NewReader(program)
	got, err := cmd.CombinedOutput()
	const want = "192.0.2.53,2001:db8::53,fe80::1%pppoe-fiber,fe80::1%eth3,192.0.2.55"
	if err != nil || string(got) != want {
		t.Fatalf("WAN DNS got %q want %q: %v", got, want, err)
	}
}
