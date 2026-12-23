package openwrt

// 绝对路径读取正式配置. 接口列表仅输出 AP 的展示字段.
const wifiCursor = `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/wireless", source = fs.readfile(path);
let radios = [], networks = [], devices = {}, interfaces = [], blocks = [], blockedMACs = [];
` + deviceBlockHelpers + wifiPolicyCode + `
let policiesLoaded = false;
function policy(name) {
    if (!name || !match(name, /^cbw[0-9a-f]{8}$/)) return null;
    if (!policiesLoaded) {
        if (!cfg.load("/etc/config/network") || !cfg.load("/etc/config/firewall")) exit(1);
        policiesLoaded = true;
    }
    return wifiPolicy(name);
}
function disabled(s) {
    return index(["1", "on", "true", "yes"], lc(s.disabled || "")) >= 0;
}
function inactive(s) {
    return disabled(s) || devices[s.device]?.disabled === true;
}
function network(s) {
    return type(s.network) == "array" ? (length(s.network) == 1 ? s.network[0] : "") : s.network;
}
function managed(s) {
    return index(["lan", "cb_local"], network(s)) >= 0 || policy(network(s)) != null;
}
// 检查其它 AP, 站点和 VLAN 配置, 同时覆盖列表和空格分隔的 network.
function referenced(cursor, name, group) {
    let used = false;
    cursor.foreach("wireless", null, function(s) {
        if (!s.network || length(filter(group, member => member[".name"] === s[".name"]))) return;
        let names = type(s.network) === "array" ? s.network : [s.network];
        for (let value in names)
            if (index(split(value, /[ \t]+/), name) >= 0) used = true;
    });
    return used;
}
function dual(a, b) {
    let first = devices[a]?.band, second = devices[b]?.band;
    return (first === "2g" && second === "5g") || (first === "5g" && second === "2g");
}
// 开放热点按卡皮巴拉写入的分组标记识别, 保留已有同名开放热点各自的管理范围.
function simple(s) {
    let radio = devices[s.device];
    if (!radio || !managed(s) || index(["2g", "5g"], radio.band) < 0) return false;
    if (s.encryption === "none") {
        if (!s.capybara_group || s.key != null || s.ieee80211w != null) return false;
    } else if (index(["psk2", "sae-mixed", "sae"], s.encryption) < 0 ||
        type(s.key) != "string" || !match(s.key, /^[ -~]{8,63}$/)) return false;
    let allowed = ["device","mode","network","ssid","encryption","key","ieee80211w","disabled","capybara_group"];
    if (simpleBlockOptions(s, blockedMACs))
        push(allowed, "macfilter", "maclist", "capybara_block", "capybara_macfilter");
    for (let key, value in s)
        if (substr(key, 0, 1) !== "." && index(allowed, key) < 0) return false;
    return true;
}
function groupSignature(s, off) {
    return sprintf("%J", [s.capybara_group, s.ssid, s.key, s.encryption, network(s), s.ieee80211w, off]);
}
let groups = {}, candidates = {}, byID = {};
if (source != null) {
    if (!cfg.load(path)) exit(1);
    blocks = deviceBlocks(cfg);
    blockedMACs = blocks == null ? null : map(blocks, row => row.mac);
    cfg.foreach("wireless", "wifi-device", function(s) {
        let id = s[".name"];
        let band = s.band || (s.hwmode == "11a" ? "5g" : (s.hwmode == "11g" ? "2g" : ""));
        devices[id] = { id, band, disabled: disabled(s) };
        push(radios, devices[id]);
    });
    cfg.foreach("wireless", "wifi-iface", function(s) { push(interfaces, s); });
    for (let s in interfaces) {
        if (s.mode !== "ap" || !simple(s)) continue;
        // 双频热点停用后仍按同一组展示. 状态不同的接口各自管理, 密钥仅在路由器内比较.
        let signature = groupSignature(s, inactive(s));
        if (!candidates[signature]) candidates[signature] = [];
        push(candidates[signature], s);
        byID[s[".name"]] = candidates[signature];
    }
} else if (fs.lstat(path)) exit(1);
let consumed = {};
for (let s in interfaces) {
    let id = s[".name"], radio = s.device || "";
    if (s.mode !== "ap" || consumed[id]) continue;
    let peers = byID[id], owner = policy(network(s));
    let entry = {
        id, radio, ssid: s.ssid || "", encryption: s.encryption || "none",
        disabled: inactive(s),
        internet: owner ? owner.internet : network(s) !== "cb_local",
        lan: owner ? owner.lan : false, admin: owner ? owner.admin : false,
        canToggle: managed(s),
        canChangeBands: peers != null
    };
    groups[id] = [s];
    if (length(peers) === 2 && dual(radio, peers[1].device)) {
        entry.secondary = peers[1].device;
        consumed[peers[1][".name"]] = true;
        push(groups[id], peers[1]);
    }
    if (owner) {
        entry.gateway = owner.gateway;
        if (owner.limit) entry.limit = owner.limit;
        if (referenced(cfg, network(s), groups[id])) {
            entry.canToggle = false;
            entry.canChangeBands = false;
        }
    }
    push(networks, entry);
}
`

const wifiReadCode = wifiCursor + wifiRevisionCode + wifiClientsCode + wifiRadioDetailsCode + `
for (let entry in networks) {
    entry.revision = apRevision(entry);
    // 仅给读取接口标出共享 LAN, 独立网段的 admin 仍由受管规则定义.
    if (network(groups[entry.id][0]) === "lan") entry.adminInherited = true;
}
let wireless = wirelessData();
let config = {radios, networks, details:radioDetails(null, wireless)};
addRuntime(config, wireless);
printf("%J", config);
`

// 整点采样和无线重载前只查询热点归属和运行状态.
const wifiTrafficReadCode = wifiCursor + wifiClientsCode + `
let config = {radios, networks};
addRuntime(config, wirelessData(), true);
printf("%J", config);
`

const wifiWritePrelude = wifiCursor + `
let req = json(fs.stdin.read("all"));
function done(state) { printf("%J", {state}); exit(0); }
function pending() {
    let staged = uci.cursor();
    return length(staged.changes("wireless")) > 0 ||
        ((req.add || req.toggle || req.delete) && length(staged.changes("firewall")) > 0);
}
function set(id, key, value) {
    if (!cfg.set("wireless", id, key, value)) exit(1);
}
`

const wifiWriteCode = wifiWritePrelude + wifiEditSnapshotCode + wifiWriteGuardCode + wifiRevisionCode + `
let preview = null;
function reportPlan() {
    preview.planned = editSnapshot(preview.current);
    printf("%J", preview);
    exit(0);
}
function newGroupID() {
    if (req.groupTag) return req.groupTag;
    let tag = trim(fs.readfile("/proc/sys/kernel/random/uuid") || "");
    if (!tag) exit(1);
    if (preview) preview.groupTag = tag;
    return tag;
}
function remove(s) {
    if (!cfg.delete("wireless", s[".name"])) exit(1);
}
// 射频可能由多个接口共用. 仅在其余接口都已停用时才允许随目标 SSID 开启射频.
function checkRadio(dev, ownID) {
    if (!devices[dev]) done("conflict");
    if (!devices[dev].disabled) return;
    for (let s in interfaces)
        if (s.device === dev && s[".name"] !== ownID && !disabled(s)) done("conflict");
}
let item = req.add || req.delete || req.toggle || req.bands || req.power || req.edit;
if (!item || !devices[item.radio] || pending()) done("conflict");
let group = req.add ? [] : groups[item.id], ap = group ? group[0] : null;
// 预检和提交共用原始网卡分组. 在修改网段或无线配置前拦截过期的编辑和删除.
if (!req.add) {
    if (!ap || ap.device !== item.radio || ap.ssid !== item.ssid) done("conflict");
    if (length(group) !== (item.secondary ? 2 : 1) ||
        (item.secondary && group[1].device !== item.secondary)) done("conflict");
}
let off = req.add ? item.disabled : (req.power ? !req.power.enabled : inactive(ap));
let wanted = req.radios || map(group, s => s.device);
if (req.add) {
    wanted = [item.radio];
    if (item.secondary) push(wanted, item.secondary);
}
// 预检先于网段和防火墙变更. 二次提交时由 expect 核对同一份无线文件.
if (!req.expect)
    guardWiFi(req.guarded, ap, req.delete || off ? [] : filter(wanted, dev => devices[dev]?.disabled));
// 先处理待恢复任务, 再核对弹窗中的热点版本. 后续阶段由 expect 及目标权限校验保护.
if (!req.expect && item.revision && apRevision(filter(networks, n => n.id === item.id)[0]) !== item.revision)
    done("conflict");
let owner = ap ? policy(network(ap)) : null;
let current = owner ? network(ap) : "", target = req.target;
if (current && (req.toggle || req.delete) && cfg.get_all("firewall", current + "_limit") && !owner.limit)
    done("conflict");
if ((req.toggle || req.bands) && current && referenced(cfg, current, group)) done("conflict");
// 网段配置分两步执行. 在写入无线前核实原配置、目标权限和网络归属.
function verifyTarget() {
    if (req.check) {
        let checked = {state:"checked", current, before:b64enc(source),
            internet:owner ? owner.internet : !!ap && network(ap) !== "cb_local",
            lan:owner ? owner.lan : false, admin:owner ? owner.admin : false};
        // 在仅驻内存的 UCI 游标中预演同一次编辑, 生成断电后可识别的目标状态.
        if (req.toggle && current) {
            preview = checked;
            preview.zone = owner;
            preview.initial = editSnapshot(current);
            return;
        }
        printf("%J", checked);
        exit(0);
    }
    if (!req.expect || b64dec(req.expect) !== source || (req.current || "") !== current ||
        (current && current !== target)) done("conflict");
    let p = policy(target), access = req.add || req;
    if (!p || referenced(cfg, target, group) ||
        (cfg.get_all("firewall", target + "_limit") && !p.limit) ||
        (p.limit?.upload || 0) !== (access.limit?.upload || 0) ||
        (p.limit?.download || 0) !== (access.limit?.download || 0) ||
        p.internet !== access.internet || p.lan !== access.lan || p.admin !== access.admin) done("conflict");
}
if (req.delete) {
    // 只为最后一个使用独立网段的热点准备清理记录. 双频接口作为一个整体检查.
    if (current && referenced(cfg, current, group)) current = "";
    if (req.check) {
        printf("%J", {state:"checked", before:b64enc(source), current, zone:current ? owner : null});
        exit(0);
    }
    if (!req.expect || b64dec(req.expect) !== source || (req.current || "") !== current) done("conflict");
    for (let s in group) remove(s);
} else {
` + wifiEditCode + `
}
if (preview) reportPlan();
` + wifiCommitCode

const wifiCommitCode = `
if (pending() || fs.readfile(path) !== source) done("conflict");
if (!cfg.commit("wireless")) exit(1);
// 原始文件只交给服务进程用于失败回滚, 按字节保留匿名段和其它接口配置.
let saved = fs.readfile(path);
if (saved == null) exit(1);
// 仅清理删除后已无其它无线接口引用的独立网段.
if (req.delete && current) {
    let disk = uci.cursor();
    if (!disk.load(path) || referenced(disk, current, [])) current = "";
}
printf("%J", { state:"ok", before:b64enc(source), after:b64enc(saved), current });
`

// 回滚时再次核对正式文件与暂存区. 使用同目录私有临时文件原子替换.
const wifiRollbackCode = `
let fs = require("fs"), uci = require("uci"), path = "/etc/config/wireless";
let snapshot = json(fs.stdin.read("all"));
let old = b64dec(snapshot.before), saved = b64dec(snapshot.after);
function unchanged() {
    return !length(uci.cursor().changes("wireless")) && fs.readfile(path) === saved;
}
if (!old || !saved || !unchanged()) exit(1);
let tmp = path + ".capybara-rollback";
let f = fs.open(tmp, "wx", 384);
if (!f) exit(1);
let n = f.write(old);
f.close();
if (n !== length(old) || fs.readfile(tmp) !== old || !unchanged() || !fs.rename(tmp, path)) {
    fs.unlink(tmp);
    exit(1);
}
`
