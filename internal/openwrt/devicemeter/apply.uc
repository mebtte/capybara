// 设备和热点共用地址分类函数. 无线与有线接口均取运行中的内网端口.
function deviceState() {
    config.foreach("firewall", "zone", function(zone) {
        if (zone.name !== "wan" && zone.name !== "wan6") return;
        for (let field in [zone.network, zone.device]) {
            for (let value in type(field) === "array" ? field : split(field || "", /[ \t]+/))
                if (value) uplinks[value] = true;
        }
    });
    for (let net in networks)
        if (uplinks[net.interface]) outside[net.l3_device || net.device] = true;
    for (let dev in keys(uplinks)) outside[dev] = true;
    let ports = devicePorts(localPorts, outside, function(dev) {
        let dir = "/sys/class/net/" + dev + "/brif";
        if (!fs.stat(dir)) return null;
        return fs.lsdir(dir) || [];
    });
    return {ports, prefixes:meterNetworks(networks, uplinks)};
}
function deviceQuery(cmd) {
    let p = fs.popen(cmd, "r");
    if (!p) exit(1);
    let text = p.read("all") || "";
    return p.close() === 0 ? text : null;
}
let state = deviceState();
let table = deviceQuery("/usr/sbin/nft -t -n list table " + deviceTable + " 2>/dev/null");
if (table == null) {
    let tables = deviceQuery("/usr/sbin/nft list tables netdev");
    if (tables == null || index(tables, "table " + deviceTable + "\n") >= 0) exit(1);
}
let epoch = replace(trim(fs.readfile("/proc/sys/kernel/random/uuid") || ""), /-/g, "");
let batch = deviceBatch(table || "", state.ports, state.prefixes, epoch);
if (batch) {
    let apply = fs.popen("/usr/sbin/nft -f -", "w");
    if (!apply || apply.write(batch) !== length(batch) || apply.close() !== 0) exit(1);
}
