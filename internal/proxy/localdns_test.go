package proxy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// UCI 和主机文件都来自独立样本. 默认上游切换到 DoH 时, 本地例外应保持一致.
func TestLocalDNSDomains(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "more"), 0700); err != nil {
		t.Fatal(err)
	}
	write("hostname", "OpenWrt\n")
	write("hosts", "192.168.1.4 NAS My.Files. # staff\nfe80::1 Router.Home\ninvalid ignore.me\n")
	write("extra", "192.168.1.5 Desk.Dev.\n")
	write("more/record", "fd00::1 switch\n")
	write("more/.hidden", "192.168.1.2 hidden.home\n")
	write("leases", `0 02:00:00:00:00:02 192.168.1.2 Phone *
1 02:00:00:00:00:03 192.168.1.3 expired *
0 02:00:00:00:00:04 192.168.1.4 www.google.com *
0 02:00:00:00:00:05 192.168.1.5 * *
`)
	program := `let fs = require("fs");
` + strings.NewReplacer(
		"/proc/sys/kernel/hostname", dir+"/hostname",
		"/etc/hosts", dir+"/hosts",
		"/tmp/dhcp.leases", dir+"/leases",
	).Replace(script("localdns.uc")) + `
let main = {".type":"dnsmasq", ".name":"main", domain:"OFFICE.", local:"/private/",
    address:["/tools.example/10.0.0.1","/#/0.0.0.0"], addnhosts:ARGV[0]+"/extra", hostsdir:ARGV[0]+"/more"};
let entries = [main,
    {".type":"dnsmasq",".name":"other",port:"5353",domain:"other.example"},
    {".type":"dnsmasq",".name":"disabled",disabled:"on",domain:"off.example"},
    {".type":"domain",capybara:"host-v1",name:"Alias.Example.",ip:"192.168.1.4"},
    {".type":"domain",instance:"other",name:"other.domain"},
    {".type":"hostrecord",name:["media,server","NAS"]},
    {".type":"host",name:"static"},
    {".type":"host",name:"disabled",enable:"0"},
    {".type":"cname",cname:"canonical.example",target:"target.example"},
    {".type":"hostrecord",name:["*.invalid", "x..example", "bad#name", "127.0.0.1"]}
];
let cfg = {
    load: path => path === "/etc/config/dhcp",
    foreach: function(pkg, kind, cb) {
        for (let row in entries) if (!kind || kind === row[".type"]) cb(row);
    }
};
let splitDNS = "/corp.example/dev.example/192.168.1.2#5353";
main.server = [splitDNS, "1.1.1.1", "/#/192.168.1.4", "//192.168.1.1"];
let before = localDNSDomains(cfg);
main.server = [splitDNS];
main.serversfile = "/var/run/capybara-doh/servers";
if (sprintf("%J",before) !== sprintf("%J",localDNSDomains(cfg))) die("DoH changed local names");
printf("%J",before);
`
	cmd := exec.CommandContext(t.Context(), "ucode", "-", dir)
	cmd.Stdin = strings.NewReader(program)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var got []string
	want := []string{"+.home.arpa", "+.in-addr.arpa", "+.ip6.arpa", "+.lan", "+.local", "+.localhost",
		"+.office", "+.private", "+.corp.example", "+.dev.example", "+.tools.example",
		"alias.example", "media", "server", "nas", "static", "canonical.example", "openwrt",
		"my.files", "router.home", "desk.dev", "switch", "phone"}
	slices.Sort(want)
	if err := json.Unmarshal(out, &got); err != nil || !slices.Equal(got, want) {
		t.Fatalf("local DNS rules: %s, want %v", out, want)
	}
}
