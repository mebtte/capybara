package runtime

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// procd 按实例参数决定是否重启. 核对整份参数, 确保换线只改变代理的出口标识.
func TestServiceWANReload(t *testing.T) {
	dir := t.TempDir()
	fixture(t, dir, "network.sh", `
network_find_wan() { wan="wan$n"; }
network_get_device() { dev="eth$n"; }
network_get_ipaddr() { addr="192.0.$n.15"; }
network_get_gateway() { gw="192.0.$n.1"; }
network_find_wan6() { return 1; }
`)
	script := strings.NewReplacer(
		"/var/run/capybara-doh", "./run",
		"/lib/functions/network.sh", "./network.sh",
		"/usr/bin/ucode", "mock_ucode",
	).Replace(service) + `
set -e
mock_ucode() { echo "$2"; }
start() { start_service "$@"; }
json_load_file() { :; }
json_select() { :; }
json_get_keys() { ids="1 2 3"; }
json_get_var() {
    if [ "$1" = target ]; then
        target=""
        if [ "$id" = 2 ]; then target="s0123456789abcdef"; fi
    else
        url="https://dns$id.example/dns-query"
    fi
}
json_get_values() { bootstrap="192.0.2.1 192.0.2.2"; }
procd_open_instance() { instance=$1; }
procd_set_param() { echo "$instance $*"; }
procd_close_instance() { :; }
n=2
reload_service
start_service
: > ./run/active
echo ---
reload_service
echo ---
n=3
reload_service
echo ---
reload_service
`
	// 兼容使用 dash 的开发机. OpenWrt 的 ash 支持服务脚本中的引导地址替换语法.
	sh := "sh"
	if exec.Command(sh, "-c", `v="1 2"; : "${v// /,}"`).Run() != nil {
		sh = "bash"
	}
	cmd := exec.Command(sh, "-c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	parts := strings.Split(string(out), "---\n")
	if err != nil || len(parts) != 4 {
		t.Fatalf("%v: %s", err, out)
	}
	const old = "env CAPYBARA_DOH_ROUTE=wan2/eth2/192.0.2.15/192.0.2.1////"
	const next = "env CAPYBARA_DOH_ROUTE=wan3/eth3/192.0.3.15/192.0.3.1////"
	if !strings.HasPrefix(parts[0], "prepare\n") ||
		!strings.Contains(parts[0], "upstream19553 "+old) || !strings.Contains(parts[0], "upstream19555 "+old) ||
		strings.Contains(parts[0], "upstream19554") || strings.Contains(parts[0], "dns2.example") ||
		!strings.Contains(parts[0], "monitor command mock_ucode /opt/capybara-doh/monitor.uc watch") ||
		strings.Count(parts[0], old) != 2 {
		t.Fatalf("startup: %s", parts[0])
	}
	want := "refresh\n" + strings.TrimPrefix(parts[0], "prepare\n")
	if parts[1] != want || parts[2] != strings.ReplaceAll(want, old, next) || parts[3] != parts[2] {
		t.Fatalf("reload parameters: %s", out)
	}
}

// 使用 OpenWrt 原生 jshn, 核对代理项的空引导数组和相邻直连项的缺省出口.
func TestNativeProviderInstances(t *testing.T) {
	const jshn = "/usr/share/libubox/jshn.sh"
	if _, err := os.Stat(jshn); err != nil {
		t.Skip("requires OpenWrt jshn")
	}
	dir := t.TempDir()
	fixture(t, dir, "config.json", `{"providers":[
		{"url":"https://proxy.example/dns-query","bootstrap":[],"target":"s0123456789abcdef"},
		{"url":"https://direct.example/dns-query","bootstrap":["192.0.2.1"]},
		{"url":"https://group.example/dns-query","bootstrap":["192.0.2.2"],"target":"g0123456789abcdef"}]}`)
	script := strings.NewReplacer("/var/run/capybara-doh", "./run", "/opt/capybara-doh/config.json", "./config.json").Replace(service) + `
. /usr/share/libubox/jshn.sh
wan_route() { :; }
procd_open_instance() { instance=$1; }
procd_set_param() { echo "$instance $*"; }
procd_close_instance() { :; }
start_service network
`
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "upstream19554 command /usr/sbin/https-dns-proxy") ||
		!strings.Contains(string(out), "-r https://direct.example/dns-query -b 192.0.2.1") || strings.Count(string(out), "/usr/sbin/https-dns-proxy") != 1 {
		t.Fatalf("direct instances: %v, %s", err, out)
	}
}
