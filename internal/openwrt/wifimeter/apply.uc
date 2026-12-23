let fs = require("fs"), lockPath = "/var/run/capybara-wifi-traffic.lock";
let entry = fs.lstat(lockPath);
if (entry && entry.type !== "file") exit(1);
let lock = fs.open(lockPath, "a", 384);
if (!lock || !lock.lock("x")) exit(1);

function meterState() {
    let bus = require("ubus").connect(null, 2), status;
    try { status = bus?.call("network.wireless", "status", {}); } catch (e) {}
    // 纯有线路由器可能没有无线对象. 无线配置存在且查询暂时失败时沿用内核中的规则.
    if (status == null && fs.stat("/etc/config/wireless")) exit(0);
    let state = meterAPs(status || {}, function(dev) {
        let raw = fs.readfile("/sys/class/net/" + dev + "/ifindex");
        return raw == null ? null : int(trim(raw));
    });
    if (!length(keys(state.devices))) return state;
    let cfg = require("uci").cursor(), wan = {};
    if (!cfg.load("/etc/config/firewall")) exit(1);
    cfg.foreach("firewall", "zone", function(zone) {
        if (zone.name !== "wan" && zone.name !== "wan6") return;
        for (let field in [zone.network, zone.device]) {
            for (let value in type(field) === "array" ? field : split(field || "", /[ \t]+/))
                if (value) wan[value] = true;
        }
    });
    state.networks = meterNetworks(bus.call("network.interface", "dump", {})?.interface, wan);
    return state;
}

// 查询失败时通过表清单区分首次加载和临时故障. 所有变更由一个 nft 事务提交.
function meterQuery(cmd) {
    let p = fs.popen(cmd, "r");
    if (!p) exit(1);
    let text = p.read("all") || "";
    return p.close() === 0 ? text : null;
}
let state = meterState();
let table = meterQuery("/usr/sbin/nft -n list table " + meterTable + " 2>/dev/null");
if (table == null) {
    if (!length(keys(state.devices))) exit(0);
    let tables = meterQuery("/usr/sbin/nft list tables netdev");
    if (tables == null || index(tables, "table " + meterTable + "\n") >= 0) exit(1);
}
let epoch = replace(trim(fs.readfile("/proc/sys/kernel/random/uuid") || ""), /-/g, "");
let batch = meterBatch(table || "", state, epoch);
if (batch) {
    let apply = fs.popen("/usr/sbin/nft -f -", "w");
    if (!apply || apply.write(batch) !== length(batch) || apply.close() !== 0) exit(1);
}
