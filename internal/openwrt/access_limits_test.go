package openwrt

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 模拟开机, fw4 重载和接口事件. 脚本独立读取临时 UCI, 由命令替身截获完整 nft 批次.
func nativeAccessUCI(t *testing.T) (func(string, string), func(string, bool) string) {
	t.Helper()
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("delta/empty", "")
	write("overlay/empty", "")
	write("sys/eth0/type", "1\n")
	write("ports", accessInput("80 443 8080"))
	write("input", "")
	write("active", "")
	write("batch", "")
	write("apply", `cat > "$1/batch"
if test -f "$1/reject" && grep -q cb-limit "$1/batch"; then exit 1; fi
`)
	script := strings.NewReplacer(
		"cursor()", fmt.Sprintf("cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay"),
		`require("ubus").connect(null, 1)`, `{call: (obj) => json(fs.readfile("`+dir+`/" + obj) || "{}")}`,
		"/etc/config/", dir+"/", accessInputPath, dir+"/ports",
		"/sys/class/net/", dir+"/sys/", "/var/run/capybara-access.lock", dir+"/lock",
		"/usr/sbin/nft -n list chain inet fw4 input", "cat "+dir+"/input",
		"/usr/sbin/nft -n list chain inet fw4 capybara_ssh", "cat "+dir+"/ssh-chain",
		"/usr/sbin/nft -n list chain inet fw4 capybara_access", "cat "+dir+"/active",
		"/usr/sbin/nft -n list table inet capybara_wire", "cat "+dir+"/previous",
		"/usr/sbin/nft list tables inet", "true",
		"/usr/sbin/nft -c -f -", "false", "/usr/sbin/nft -f -", "sh "+dir+"/apply "+dir,
		"logger -t capybara-access", "exit 2 #",
	).Replace(accessShell)
	for _, live := range []string{"/usr/sbin/nft", "/usr/bin/capybara", "/etc/", "/sys/class/net/", "/var/run/", "cursor()", `require("ubus")`, "logger -t"} {
		if strings.Contains(script, live) {
			t.Fatalf("unisolated command or path %q", live)
		}
	}
	run := func(action string, success bool) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
		cmd.Env = append(os.Environ(), "ACTION="+action)
		if out, err := cmd.CombinedOutput(); (err == nil) != success {
			t.Fatalf("%s: %v %s", action, err, out)
		}
		data, err := os.ReadFile(dir + "/batch")
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	return write, run
}

func TestAccessNativeWiFiLimitsUCI(t *testing.T) {
	write, run := nativeAccessUCI(t)
	write("network", `config interface 'lan'
 option device 'eth0'
config interface 'cbw12345678'
 option device 'br-cbw12345678'
 option ipaddr '192.168.240.1'
`)
	const zone = `config zone 'cbw12345678'
 option name 'cbw12345678'
`
	const limit = `config capybara_wifi_limit 'cbw12345678_limit'
 option upload '1000'
 option download '2000'
`
	write("firewall", zone+limit)
	if got := run("ifup", true); got != "" {
		t.Fatal("missing fw4 entry", got)
	}
	write("input", accessInput("80 443 8080"))
	batch := run("reload", true)
	if !strings.Contains(batch, `accept comment "cb-wired"`) || strings.Contains(batch, "cb-wifi-") ||
		!wifiLimitActive(batch, "cbw12345678", WiFiLimit{Upload: 1000, Download: 2000}) {
		t.Fatal(batch)
	}
	t.Run("nftCheck", func(t *testing.T) {
		// 使用独立表名和只校验模式, 让内核核对完整规则语法.
		nft, err := exec.LookPath("nft")
		if err != nil || os.Geteuid() != 0 {
			t.Skip("requires nft and root")
		}
		cmd := exec.CommandContext(t.Context(), nft, "-c", "-f", "-")
		safe := strings.NewReplacer("inet fw4", "inet cb_test_fw4", "inet capybara_wire", "inet cb_test_wire").Replace(batch)
		cmd.Stdin = strings.NewReader("table inet cb_test_fw4 {\n chain input { }\n " + accessTable + "}\n" + safe)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("nft: %v %s", err, out)
		}
	})
	write("previous", batch)
	write("firewall", zone+strings.Replace(limit, "1000", "0", 1))
	if got := run("ifup", true); !wifiLimitActive(got, "cbw12345678", WiFiLimit{Download: 2000}) {
		t.Fatal(got)
	}
	for _, config := range []string{zone, zone + limit + " option custom '1'\n", zone + limit + "config zone\n option name 'wan'\n list network 'cbw12345678'\n"} {
		write("firewall", config)
		if got := run("reload", true); !wifiLimitActive(got, "cbw12345678", WiFiLimit{}) || !strings.Contains(got, accessDeny) {
			t.Fatal(got)
		}
	}
	// fw4 重载后限速应用失败时恢复管理入口. 旧入口仍在时保留原批次.
	write("firewall", zone+limit)
	write("reject", "")
	if got := run("reload", false); strings.Contains(got, "cb-limit") || !strings.Contains(got, accessDeny) {
		t.Fatal(got)
	}
	write("active", accessDeny)
	if got := run("ifupdate", false); got != batch {
		t.Fatal(got)
	}
}
