const deviceTable = "netdev capybara_device_traffic";

// 仅在内网接入口挂钩. 网桥按成员计数, 同桥转发分别归给发送和接收端, 路由转发只经过一个入口.
function devicePorts(local, outside, members) {
    let ports = {};
    for (let dev in local) {
        if (outside[dev]) continue;
        let list = members(dev);
        for (let port in list == null ? [dev] : list) {
            let valid = match(port, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/);
            if (!valid || valid[0] !== port || port === "lo" || outside[port]) continue;
            ports[port] = true;
        }
    }
    return sort(keys(ports));
}

// 同一 MAC 漫游时共享计数. 仅替换挂钩和本地前缀, 保留四个有容量和空闲期限的内核集合.
function deviceBatch(table, ports, networks, epoch) {
    let marker = false, clear = "", sets = {};
    for (let line in split(table, "\n")) {
        let text = trim(line), m;
        if (match(text, /^chain cb_device_v1_[0-9a-f]{32} \{/)) {
            if (marker) exit(1);
            marker = true;
        } else if ((m = match(text, /^chain ((up|down)_[0-9]+) \{/))) {
            clear += "destroy chain " + deviceTable + " " + m[1] + "\n";
        } else if ((m = match(text, /^set ((internet|lan)_(up|down)) \{/))) {
            sets[m[1]] = true;
        } else if (match(text, /^(chain |set |map |counter [^ ]+ \{)/) && !match(text, /^set lan[46] \{/)) exit(1);
    }
    if (table && (!marker || length(keys(sets)) !== 4)) exit(1);
    if (!marker && !length(ports)) return "";
    if (!marker && !match(epoch, /^[0-9a-f]{32}$/)) exit(1);
    let batch = marker ? clear : "create table " + deviceTable + "\nadd chain " + deviceTable + " cb_device_v1_" + epoch + "\n";
    for (let field in ["lan4","lan6"]) {
        let set = deviceTable + " " + field;
        if (marker) batch += "destroy set " + set + "\n";
        let ip = field === "lan4" ? "ipv4_addr" : "ipv6_addr";
        batch += "add set " + set + " { type " + ip + "; flags interval; auto-merge; elements = { " +
            join(", ", networks[field]) + " } }\n";
    }
    for (let dir in ["up","down"]) {
        let up = dir === "up", mac = up ? "saddr" : "daddr", peer = up ? "daddr" : "saddr";
        let count = {};
        for (let scope in ["internet","lan"]) {
            let name = scope + "_" + dir;
            if (!marker) batch += "add set " + deviceTable + " " + name +
                " { type ether_addr; flags dynamic,timeout; timeout 2d; size 2048; }\n";
            count[scope] = "update @" + name + " { ether " + mac + " timeout 2d counter } return\n";
        }
        for (let i = 0; i < length(ports); i++) {
            let chain = deviceTable + " " + dir + "_" + i, rule = "add rule " + chain + " ";
            batch += sprintf("add chain %s { type filter hook %s device \"%s\" priority -316; policy accept; }\n",
                chain, up ? "ingress" : "egress", ports[i]);
            // 广播和组播只有发送设备可唯一识别. 同一帧按对端地址归入一个分类.
            batch += rule + "ether " + mac + " & 01:00:00:00:00:00 != 00:00:00:00:00:00 return\n";
            batch += rule + "ip " + peer + " @lan4 " + count.lan;
            batch += rule + "ip6 " + peer + " @lan6 " + count.lan;
            batch += rule + "ether type { ip, ip6 } " + count.internet;
            batch += rule + count.lan;
        }
    }
    return batch;
}
