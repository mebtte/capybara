package openwrt

import (
	"context"
	"net/netip"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"capybara/internal/doh"
)

const dohServers = "/var/run/capybara-doh/servers"

// 分域转发和本地域名在每次提交时原样合并. 版本只覆盖默认上游、实例和相关开关.
type dohUpstream struct {
	Instance    string   `json:"instance"`
	Server      []string `json:"server"`
	NoResolv    string   `json:"noresolv"`
	ResolvFile  string   `json:"resolvfile"`
	ServersFile string   `json:"serversfile"`
	Strict      string   `json:"strictorder"`
	All         string   `json:"allservers"`
}

func (u dohUpstream) encrypted(strategy string) dohUpstream {
	u.Server = []string{}
	u.NoResolv, u.ServersFile = "1", dohServers
	u.Strict, u.All = "0", "0"
	if strategy == "ordered" {
		u.Strict = "1"
	}
	if strategy == "parallel" {
		u.All = "1"
	}
	return u
}

func (u dohUpstream) supported() bool {
	if u.Instance == "" || u.Server == nil || u.ServersFile != "" || len(u.Server) > 32 ||
		(u.ResolvFile != "" && (!filepath.IsAbs(u.ResolvFile) || filepath.Clean(u.ResolvFile) != u.ResolvFile)) {
		return false
	}
	for _, flag := range []string{u.NoResolv, u.Strict, u.All} {
		switch strings.ToLower(flag) {
		case "", "0", "1", "true", "on", "yes", "false", "off", "no":
		default:
			return false
		}
	}
	// 本机转发器可能已经接管 DNS. 对未知格式和第三方上游留给管理员核对.
	for _, s := range u.Server {
		host, port, custom := strings.Cut(s, "#")
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.IsGlobalUnicast() || ip.Zone() != "" {
			return false
		}
		if custom {
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				return false
			}
		}
	}
	return true
}

const dohDNSCode = `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor(), req = json(fs.stdin.read("all"));
let path = "/etc/config/dhcp", source = fs.readfile(path);
function fail(reason) { printf("%J", {reason}); exit(0); }
function staged() { return length(uci.cursor().changes("dhcp")) > 0; }
if (staged()) fail("pending");
if (!source || !cfg.load("/etc/config/dhcp")) exit(1);
let active = [];
cfg.foreach("dhcp", "dnsmasq", function(s) {
    if (index(["1","on","yes","true"], lc(s.disabled || "")) < 0 && s.port !== "0") push(active, s);
});
if (length(active) != 1) fail("conflict");
let s = active[0], id = s[".name"];
if ((s.port && s.port !== "53") || s.doh_server || s.doh_backup_server || s.doh_backup_noresolv) fail("conflict");
let rules = [], defaults = [], servers = s.server || [];
if (type(servers) !== "array") servers = [servers];
for (let addr in servers) {
    if (index(addr, "/#/") === 0) fail("conflict");
    if (index(addr, "/") === 0) push(rules, addr);
    else push(defaults, addr);
}
let current = {instance: s[".anonymous"] ? "@dnsmasq" : id, server:defaults};
for (let k in ["noresolv","resolvfile","serversfile","strictorder","allservers"]) current[k] = s[k] || "";
if (!req.next) { printf("%J", {current}); exit(0); }
for (let k,v in current) {
    if (sprintf("%J", v) !== sprintf("%J", req.before[k])) fail("changed");
}
for (let k in ["noresolv","serversfile","strictorder","allservers","server"]) {
    let val = req.next[k];
    if (sprintf("%J", current[k]) === sprintf("%J", val)) continue;
    if (k === "server") val = [...rules, ...val];
    if (length(val)) {
        if (!cfg.set("dhcp", id, k, val)) exit(1);
    } else if (s[k] != null && !cfg.delete("dhcp", id, k)) exit(1);
}
if (staged()) fail("pending");
if (fs.readfile(path) !== source) fail("changed");
if (!cfg.commit("dhcp")) exit(1);
printf("%J", {current:req.next});
`

func (c *Client) dohDNS(ctx context.Context, change any) (dohUpstream, error) {
	var reply struct {
		Current dohUpstream
		Reason  string
	}
	if err := c.runUCIScript(ctx, dohDNSCode, change, &reply); err != nil {
		return dohUpstream{}, doh.ErrConfig
	}
	switch reply.Reason {
	case "pending":
		return dohUpstream{}, doh.ErrPending
	case "conflict":
		return dohUpstream{}, doh.ErrConflict
	case "changed":
		return dohUpstream{}, doh.ErrChanged
	}
	if reply.Current.Instance == "" || reply.Current.Server == nil {
		return dohUpstream{}, doh.ErrConfig
	}
	return reply.Current, nil
}

// 即便写入命令中断, 也以磁盘回读值决定后续步骤.
func (c *Client) changeDoHDNS(ctx context.Context, before, next dohUpstream) error {
	if !reflect.DeepEqual(before, next) {
		_, writeErr := c.dohDNS(ctx, map[string]dohUpstream{"before": before, "next": next})
		current, err := c.dohDNS(ctx, struct{}{})
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, next) {
			if writeErr != nil {
				return writeErr
			}
			return doh.ErrChanged
		}
		if err := syncUCIConfig(c.dohPath("/etc/config"), "dhcp"); err != nil {
			return doh.ErrConfig
		}
	}
	return nil
}
