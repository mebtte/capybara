// 入口按防火墙授权确定. 同一接口运行多个网络时, 上行口和默认路由始终优先排除.
function proxyDevices(cfg, nets) {
    let outside = {}, uplinks = {}, lan = false, forward = false, devices = {};
    function list(value) {
        return type(value) === "array" ? value : split(value || "", /[ \t]+/);
    }
    function enabled(section) {
        return section && index(["0","off","false","no"], lc(section.enabled || "1")) < 0;
    }
    cfg.foreach("firewall","zone", function(s) {
        if (!enabled(s)) return;
        if (s.name == "lan" && index(list(s.network), "lan") >= 0) lan = true;
        if (s.name != "wan" && s.name != "wan6") return;
        for (let key in list(s.network)) uplinks[key] = true;
        for (let dev in list(s.device)) outside[dev] = true;
    });
    cfg.foreach("firewall","forwarding", function(s) {
        if (enabled(s) && s.src == "lan" && s.dest == "wan") forward = true;
    });
    for (let net in nets) {
        let dev = net.l3_device || net.device;
        if (!dev) continue;
        let wan = uplinks[net.interface] || match(net.interface || "", /^(w?wan|.*_wan)/i);
        for (let route in net.route || []) if (route.mask === 0) wan = true;
        if (wan) outside[dev] = outside[net.device || dev] = true;
    }
    for (let net in nets) {
        let name = net.interface || "", dev = net.l3_device || net.device;
        if (!net.up || net.proto !== "static" || !dev || outside[dev] || dev == "lo" ||
            !match(dev, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/)) continue;
        if (name == "lan" && lan && forward) devices[dev] = true;
        if (!match(name, /^cbw[0-9a-f]{8}$/) || dev !== "br-" + name) continue;
        let rule = cfg.get_all("firewall", name + "_wan");
        if (enabled(rule) && rule[".type"] == "rule" && rule.src == name && rule.dest == "wan" &&
            rule.proto == "all" && rule.target == "ACCEPT") devices[dev] = true;
    }
    let wan = filter(keys(outside), d => !!match(d, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/));
    return {devices, wan};
}

// 使用 netifd 当前上行接口上的 DNS. 链路本地 IPv6 地址必须带出口设备.
function wanDNS(nets, wan) {
    let servers = [];
    for (let net in nets) {
        let dev = net.l3_device || net.device;
        if (!net.up || !dev || dev === "lo" || index(wan, dev) < 0) continue;
        for (let raw in net["dns-server"] || []) {
            let ip = iptoarr(raw);
            if (!ip) continue;
            let addr = arrtoip(ip);
            if (match(addr, /^fe[89ab][0-9a-f]:/)) addr += "%" + dev;
            if (index(servers, addr) < 0) push(servers, addr);
        }
    }
    return servers;
}

// 仅接受合法的内网邻居. DHCP 为刚接入的设备补齐地址, 已观察到的 MAC 优先于旧租约.
// 转发时再匹配一次源 MAC 与地址, 避免换网后重复使用旧 IP 的设备继承原策略.
function proxySources(rows, devices, neighbors, leases, now) {
    let entries = {}, owners = {}, rules = [], v4 = [], v6 = [], clients = {}, link = [];
    for (let row in rows || []) {
        if (row.mode === "direct") continue;
        let mac = lc(row.mac);
        if (length(mac) != 17 || !match(mac,/^[0-9a-f][02468ace](:[0-9a-f]{2}){5}$/) ||
            !match(row.mode, /^(smart|global)$/) || !match(row.target, /^[sg][0-9a-f]{16}$/)) exit(1);
        entries[mac] = row.mode + "-" + row.target;
    }
    function record(ip, mac, lease) {
        let raw = iptoarr(ip);
        if (!raw) return;
        let addr = arrtoip(raw);
        if (lease && addr in owners) return;
        if (addr in owners && owners[addr] !== mac) owners[addr] = "";
        else owners[addr] = mac;
    }
    for (let line in split(neighbors,"\n")) {
        let m = match(line, /^([0-9a-fA-F.:]+) dev ([^ ]+) lladdr ([0-9a-fA-F:]{17}) /);
        if (m && devices[m[2]] && !match(line, / (FAILED|INCOMPLETE)$/)) record(m[1],lc(m[3]),false);
    }
    for (let line in split(leases, "\n")) {
        let m = match(line, /^([0-9]+) ([0-9a-fA-F:]{17}) ([0-9.]+) /);
        if (m && (int(m[1]) === 0 || int(m[1]) > now)) record(m[3], lc(m[2]), true);
    }
    for (let addr in sort(keys(owners))) {
        let mac = owners[addr];
        if (!(mac in entries)) continue;
        clients[addr] = entries[mac];
        // iOS 也会向路由器的链路本地 IPv6 地址查询 DNS. 这类来源仅加入本机 DNS 匹配.
        if (match(addr, /^fe[89ab][0-9a-f]:/)) {
            push(link, mac + " . " + addr);
            continue;
        }
        let ipv6 = index(addr,":") >= 0;
        push(ipv6 ? v6 : v4, mac + " . " + addr);
        push(rules, sprintf("SUB-RULE,(SRC-IP-CIDR,%s/%d),%s", addr, ipv6 ? 128 : 32, entries[mac]));
    }
    return {macs:sort(keys(entries)), rules, v4, v6, clients, link};
}
