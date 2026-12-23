// 沿用本地 DNS 的 hosts, 分域和租约例外. LAN 及热点仅接收 fw4 放行的查询.
let cfg = require("uci").cursor();
if (!cfg.load("/etc/config/firewall") || !cfg.load("/etc/config/dhcp")) exit(1);
let resolvers = 0;
cfg.foreach("dhcp", "dnsmasq", function(s) {
    if (!match(s.disabled || "", /^(1|on|yes|true)$/i) && (!s.port || s.port === "53")) resolvers++;
});
if (resolvers !== 1) exit(1);
let nets = require("ubus").connect(null,2)?.call("network.interface","dump",{})?.interface;
if (type(nets) !== "array") exit(1);
let outside = {}, uplinks = {}, allowed = {}, ports = {};
function list(value) {
    return type(value) === "array" ? value : split(value || "", /[ \t]+/);
}
cfg.foreach("firewall","zone",function(s) {
    if (index(["0","off","false","no"],lc(s.enabled || "1")) >= 0) return;
    if (s.name === "wan" || s.name === "wan6") {
        for (let name in list(s.network)) uplinks[name] = true;
        for (let dev in list(s.device)) outside[dev] = true;
    }
    if (s.name === "lan" || match(s.name || "", /^cbw[0-9a-f]{8}$/))
        if (index(list(s.network),s.name) >= 0) allowed[s.name] = true;
});
for (let net in nets) {
    let dev = net.l3_device || net.device;
    if (!dev) continue;
    let wan = uplinks[net.interface] || match(net.interface || "", /^(w?wan|.*_wan)/i);
    for (let route in net.route || []) if (route.mask === 0) wan = true;
    if (wan) outside[dev] = outside[net.device || dev] = true;
    if (net.up && net.proto === "static" && allowed[net.interface] &&
        (net.interface === "lan" || dev === "br-" + net.interface)) ports[dev] = true;
}
printf("%J", {local:localDNSDomains(cfg),ports:sort(filter(keys(ports), d => !outside[d]))});
