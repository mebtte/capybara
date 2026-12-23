// 在网桥的无线成员上计数, 区分共享同一网桥的有线设备和多个 AP.
function meterAPs(status, readIndex) {
    if (type(status) !== "object") exit(1);
    let devices = {}, pending = false;
    for (let id, radio in status) {
        if (radio.pending || (radio.up && type(radio.interfaces) !== "array")) pending = true;
        for (let iface in radio.interfaces || []) {
            let name = iface.ifname;
            if (radio.disabled || iface.config?.disabled === true || iface.config?.disabled === "1") continue;
            if (!iface.config?.mode) { pending = true; continue; }
            if (iface.config.mode !== "ap") continue;
            if (!name) { pending = true; continue; }
            let valid = type(name) === "string" && match(name, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/);
            if (!valid || valid[0] !== name || name === "lo") exit(1);
            let n = readIndex(name);
            if (n == null) { pending = true; continue; }
            if (type(n) !== "int" || n < 1 || n > 2147483647 || devices[n]) exit(1);
            devices[n] = name;
        }
    }
    return {devices, pending};
}

// 本机地址, 内网直连及下发前缀和专用地址按局域网统计.
// WAN 的本机地址按主机掩码加入, 同链路其它公网地址仍由公网规则匹配.
function meterNetworks(nets, wan) {
    if (type(nets) !== "array") exit(1);
    let lan4 = ["0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
        "172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/3"];
    let lan6 = ["::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8"];
    for (let net in nets) {
        if (!net.up) continue;
        let name = net.interface || "";
        let outside = wan[name] || wan[net.device] || wan[net.l3_device] || match(name, /^(w?wan|.*_wan)/i);
        for (let route in net.route || []) if (route.mask === 0) outside = true;
        for (let field in ["ipv4-address", "ipv6-address", "ipv6-prefix-assignment"]) {
            for (let addr in net[field] || []) {
                let raw = iptoarr(addr.address);
                if (!raw) exit(1);
                let ipv4 = length(raw) === 4, max = ipv4 ? 32 : 128;
                let mask = outside && field !== "ipv6-prefix-assignment" ? max : addr.mask;
                if (type(mask) !== "int" || mask < 1 || mask > max) exit(1);
                push(ipv4 ? lan4 : lan6, arrtoip(raw) + "/" + mask);
            }
        }
    }
    return {lan4, lan6};
}
