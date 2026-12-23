const meterTable = "netdev capybara_wifi_traffic";

// 独立命名计数器在链重建时保留. 同名接口重建后使用新 ifindex, 由采样端核对代际.
function meterBatch(table, state, epoch) {
    let devices = state.devices, networks = state.networks;
    let old = {}, clear = "", marker = null;
    for (let line in split(table, "\n")) {
        let text = trim(line), m = match(text, /^chain cb_wifi_v1_([0-9a-f]{32}) \{/);
        if (m) {
            if (marker) exit(1);
            marker = m[1];
        } else if ((m = match(text, /^chain ((up|down)_[1-9][0-9]*) \{/))) {
            clear += "destroy chain " + meterTable + " " + m[1] + "\n";
        } else if ((m = match(text, /^counter ((internet|lan)_(up|down)_[1-9][0-9]*) \{/))) {
            old[m[1]] = true;
        } else if (match(text, /^(chain |counter [^ ]+ \{|set |map )/) && !match(text, /^set lan[46] \{/)) {
            exit(1);
        }
    }
    if (table && !marker) exit(1);
    // 频段重载时 netifd 会短暂省略 ifname. 旧计数器留到完整快照后再回收.
    if (!length(keys(devices))) return table && !state.pending ? "delete table " + meterTable + "\n" : "";
    if (!marker && !match(epoch, /^[0-9a-f]{32}$/)) exit(1);
    let batch = marker ? clear : "create table " + meterTable + "\nadd chain " + meterTable + " cb_wifi_v1_" + epoch + "\n";
    for (let field in ["lan4","lan6"]) {
        let set = meterTable + " " + field;
        if (marker) batch += "destroy set " + set + "\n";
        let ip = field === "lan4" ? "ipv4_addr" : "ipv6_addr";
        batch += "add set " + set + " { type " + ip + "; flags interval; auto-merge; elements = { " +
            join(", ", networks[field]) + " } }\n";
    }
    for (let idx, dev in devices) {
        for (let dir in ["up", "down"]) {
            let up = dir === "up", name = dir + "_" + idx;
            let local = "lan_" + name, remote = "internet_" + name;
            for (let counter in [local, remote]) {
                if (old[counter]) delete old[counter];
                else batch += "add counter " + meterTable + " " + counter + "\n";
            }
            let chain = meterTable + " " + name, rule = "add rule " + chain + " ";
            let hook = up ? "ingress" : "egress", peer = up ? "daddr" : "saddr";
            batch += sprintf("add chain %s { type filter hook %s device \"%s\" priority -315; policy accept; }\n",
                chain, hook, dev);
            // 在透明代理接管前和回送终端时按对端分类. 非 IP 帧归入局域网.
            batch += rule + "ip " + peer + " != @lan4 counter name " + remote + " return\n";
            batch += rule + "ip6 " + peer + " != @lan6 counter name " + remote + " return\n";
            batch += rule + "counter name " + local + "\n";
        }
    }
    if (!state.pending)
        for (let counter in old) batch += "destroy counter " + meterTable + " " + counter + "\n";
    return batch;
}
