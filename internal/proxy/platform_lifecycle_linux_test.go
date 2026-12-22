package proxy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 模拟冷启动, 续租, fw4 重建与重复停用. 只替换系统配置来源和文件位置,
// 服务在测试私有目录和独立网络命名空间中运行, 无需启动卡皮巴拉.
func TestPlatformLifecycle(t *testing.T) {
	core := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if core == "" {
		t.Skip("requires a verified local Mihomo package")
	}
	dir := t.TempDir()
	ip := testPlatformIP(t, dir)
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(core, filepath.Join(dir, "mihomo")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"run", "data", "changes"} {
		if err := directory(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := seedRules(filepath.Join(dir, "data")); err != nil {
		t.Fatal(err)
	}
	const target = "g0123456789abcdef"
	conf := Config{Relay: strings.Repeat("1", 64), Enabled: true, Version: recommended, Secret: "secret", Devices: []Device{
		{MAC: "02:00:00:00:00:01", Mode: "smart", Target: target},
	}, Groups: []Group{{ID: target, Name: "group", Strategy: "fallback"}}, Rules: Rules{UpdateTarget: target}}
	cfg, err := json.Marshal(conf)
	if err != nil {
		t.Fatal(err)
	}
	write("config.json", cfg)
	template, err := buildConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	write("template.json", template)
	write("firewall", []byte(`config zone 'lan'
    option name 'lan'
    list network 'lan'

config zone 'wan'
    option name 'wan'
    list network 'wan'

config forwarding 'lan_wan'
    option src 'lan'
    option dest 'wan'
`))
	write("dhcp", []byte("config dnsmasq\n option domain 'test.lan'\n"))
	write("leases", []byte("0 02:00:00:00:00:01 192.168.1.101 dev *\n"))
	data := string(platformAssets()[0].content)
	edit := strings.NewReplacer(
		Root, dir, runDir, dir+"/run", "/sbin/ip", ip,
		"/tmp/dhcp.leases", dir+"/leases", "/etc/config/firewall", dir+"/firewall", "/etc/config/dhcp", dir+"/dhcp", "/etc/hosts", dir+"/hosts",
		"uci.cursor()", `uci.cursor("`+dir+`","`+dir+`/changes")`,
		`require("ubus").connect(null, 2)`, `{call:function() {return {interface:[
     {interface:"lan",device:"br-lan",proto:"static",up:true},
     {interface:"wan",device:"eth1",proto:"dhcp",up:true}
     ]};}}`)
	if !exists("/sys/module/nft_tproxy") {
		data = strings.ReplaceAll(data, "tproxy ' + family + ' to :19092", "counter")
	}
	write("network.uc", []byte(edit.Replace(data)))
	write("register.uc", []byte(edit.Replace(script("register.uc"))))
	platformNetTest(t, dir, `
check_rule_proxy() {
    ucode -e 'let rules = json(require("fs").readfile("run/config.json"))["rule-providers"];
    for (let name in ["domain-cn", "ip-cn"]) if (rules[name].proxy != "rule-update") exit(1);'
}
ip link set lo up
nft add table inet fw4
nft add chain inet fw4 input
ucode - probe <register.uc
ucode - on <register.uc
ucode - check <register.uc
ucode network.uc start
check_rule_proxy
grep -q 'test.lan' run/dns.json
grep -q '192.168.1.101' run/dns.json
nft list chain inet capybara_proxy select_device | grep -q 'fib daddr type local'
grep -q '192.168.1.101' run/config.json
./mihomo -d "$PWD/data" -f "$PWD/run/config.json" &
pid=$!
trap 'kill "$pid" 2>/dev/null || :' EXIT
sleep 1
echo "0 02:00:00:00:00:01 192.168.1.108 dev *" >leases
ucode network.uc watch
grep -q '192.168.1.108' run/config.json
grep -q '192.168.1.108' run/dns.json
if grep -q '192.168.1.101' run/dns.json; then exit 3; fi
echo '192.168.1.9 nas.example.org' >hosts
ucode network.uc watch
grep -q nas.example.org run/dns.json
nft flush chain inet fw4 input
ucode network.uc event
nft list chain inet fw4 input | grep -q cb-proxy-input-v1
ucode network.uc reload
check_rule_proxy
ucode network.uc stop
test ! -e run/dns.json
test ! -e run/relay
ucode network.uc stop
ucode - off <register.uc
ucode - off <register.uc
if grep -q capybara_proxy firewall; then exit 1; fi
echo "config include 'capybara_proxy'" >>firewall
echo "    option path '/etc/example'" >>firewall
if ucode - on <register.uc; then exit 2; fi
grep -q /etc/example firewall
`)
}

func testPlatformIP(t *testing.T, dir string) string {
	t.Helper()
	ip := os.Getenv("CAPYBARA_TEST_IP")
	if ip == "" {
		ip = "/sbin/ip"
	}
	if exec.Command(ip, "-Version").Run() != nil {
		t.Skip("requires ip-full")
	}
	if err := os.Symlink(ip, filepath.Join(dir, "ip")); err != nil {
		t.Fatal(err)
	}
	return "./ip"
}
