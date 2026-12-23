package proxy

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformAssets(t *testing.T) {
	root := t.TempDir()
	files := platformAssets()
	for i := range files {
		files[i].path = filepath.Join(root, files[i].path)
	}
	check := func(install bool) {
		t.Helper()
		if err := syncPlatformAssets(files, install); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	check(true)
	check(true)
	if err := discard(files[1].path); err != nil {
		t.Fatal(err)
	}
	check(true)
	altered := files[0].path
	if err := os.WriteFile(altered, []byte("# admin"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := syncPlatformAssets(files, true); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := files[0].ensure(false); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(altered); err != nil || string(b) != "# admin" {
		t.Fatal("modified admin file")
	}
	if err := discard(altered); err != nil {
		t.Fatal(err)
	}
	check(false)
	check(false)
}
func TestPlatformShell(t *testing.T) {
	for _, name := range []string{"service", "monitor", "hotplug"} {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-n")
		cmd.Stdin = strings.NewReader(script(name))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
	}
}

const sampleProxySources = `
let mac = "52:55:c0:a8:01:02", target = "s0123456789abcdef";
let rows = [{mac,mode:"smart",target}], devs = {"br-lan":true,"br-cbw01234567":true};
function neighbors(ip, dev, addr) { return ip + " dev " + dev + " lladdr " + addr + " REACHABLE\n"; }
let ns = neighbors("192.168.1.2","br-lan",mac) + neighbors("2001:db8::12","br-lan",mac) +
    neighbors("fe80::12","br-lan",mac) + neighbors("10.0.0.1","wan",mac);
let leases = "123 " + mac + " 192.168.1.2 lan *\n";
let sources = proxySources(rows, devs, ns, leases, 15);
`

func TestPlatformDeviceRoute(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	program := script("devices.uc") + script("rules.uc") + sampleProxySources + `
function check(ok) { if (!ok) die("wrong route"); }
check(length(sources.rules) === 2);
check(sources.rules[0] === "SUB-RULE,(SRC-IP-CIDR,192.168.1.2/32),smart-" + target);
check(sources.rules[1] === "SUB-RULE,(SRC-IP-CIDR,2001:db8::12/128),smart-" + target);
// 跨热点换地址时, 忽略租约中已经分配给其它设备的 IP.
let moved = neighbors("192.168.2.8","br-cbw01234567",mac) + neighbors("192.168.1.2","br-lan","52:55:c0:a8:01:06");
let next = proxySources(rows, devs, moved, leases, 15);
check(length(next.rules) === 1 && index(next.rules[0],"192.168.2.8") >= 0);
check(length(proxySources(rows,devs,"",leases,150).rules) === 0);
check(length(proxySources([{mac,mode:"direct"}],devs,ns,leases,15).rules) === 0);
let access = "REJECT";
let cfg = {
    foreach: function(pkg,type,fn) { if (type==="zone") fn({name:"wan",network:["wan"]}); },
    get_all: function() { return {".type":"rule",src:"cbw01234567",dest:"wan",proto:"all",target:access}; }
};
let nets = [{interface:"cbw01234567",device:"br-cbw01234567",up:true,proto:"static"}];
check(!length(keys(proxyDevices(cfg,nets).devices)));
access="ACCEPT";
check(length(keys(proxyDevices(cfg,nets).devices))===1);
push(nets,{interface:"wan",device:"br-cbw01234567",up:true,proto:"static"});
check(!length(keys(proxyDevices(cfg,nets).devices)));
`
	cmd := exec.CommandContext(t.Context(), "ucode", "-")
	cmd.Stdin = strings.NewReader(program)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

// 首次启用若缺少依赖, 保留用户预设的订阅和设备设置, 仅移除本次创建的暂存文件与恢复记录.
func TestPlatformDependencyFailure(t *testing.T) {
	m := Manager{root: filepath.Join(t.TempDir(), "proxy")}
	if err := directory(m.root); err != nil {
		t.Fatal(err)
	}
	c := Config{Secret: randomHex(32), Subscriptions: []Subscription{
		{ID: "s0123456789abcdef", Name: "manual", URL: "https://example.net/feed"},
	}}
	before, err := render(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(m.path(configFile), before.Settings, true); err != nil {
		t.Fatal(err)
	}
	c.Version, c.Enabled = recommended, true
	prepare := func(tmp string, _ *Config) (bool, error) {
		if err := atomicWrite(tmp, []byte("partial"), true); err != nil {
			t.Fatal(err)
		}
		return false, errPackages
	}
	for range 2 {
		err = m.commit(t.Context(), before, c, prepare, func(Progress) {})
		if !errors.Is(err, errPackages) || m.Pending() {
			t.Fatalf("unexpected failure or residue: %v", err)
		}
		entries, err := os.ReadDir(m.root)
		if err != nil || len(entries) != 1 || entries[0].Name() != configFile {
			t.Fatalf("unexpected files: %v, %v", entries, err)
		}
		if err := m.verifyFiles(before, before); err != nil {
			t.Fatal(err)
		}
	}
}

// 安装前的探测也应在只有 BusyBox ip 的基础系统中通过. 只读取正式配置.
func TestPlatformBaseFirmware(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_BASE_SYSTEM") != "1" {
		t.Skip("requires a clean OpenWrt image")
	}
	if ipFull(t.Context()) {
		t.Skip("ip-full is already available")
	}
	if err := platformPreflight(t.Context(), Config{}); err != nil {
		t.Fatal(err)
	}
}

// 模拟 procd 并行启动. 用临时内核记录首次运行时转发器的状态,
// 在发布 ready 前验证订阅下载进程还在等待.
func TestNodeDNSStartup(t *testing.T) {
	dir := t.TempDir()
	asset := strings.NewReplacer(runDir, "./run", "/usr/bin/ucode", "true", Root, "./proxy").Replace(script("service"))
	cmd := exec.CommandContext(t.Context(), "/bin/sh")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("set -eu\n" + asset + `
mkdir -p run proxy
echo 1 >run/relay
echo '{}' >run/node-dns.json
cat >proxy/mihomo <<'CORE'
#!/bin/sh
test -s run/dns.ready && test "$1" = -d && test "$4" = ./run/config.json
CORE
chmod 700 proxy/mihomo
procd_open_instance() { name="$1"; }
procd_close_instance() { :; }
procd_set_param() {
    if [ "$name" = core ] && [ "$1" = command ]; then
        shift
        "$@" &
        pid=$!
    fi
}
start_service
sleep 0.1
kill -0 "$pid"
echo 1 >run/dns.ready
wait "$pid"
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("转发器启动顺序异常: %v %s", err, out)
	}
}
