package openwrt

// 每个热点订阅一次. 探测和认证请求在本机过滤, 始终返回 ubus 成功状态,
// 避免影响开启 notify_response 的热点. 热点信息在订阅时获取, 保留短连接的名称和频段.
const wifiEventsCode = `
let loop = require("uloop"), fs = require("fs"), ubus = require("ubus");
loop.init();
let bus = ubus.connect(null, 1);
if (!bus || !loop.handle(0, function() { loop.end(); }, loop.ULOOP_READ)) exit(1);

function send(data) {
    printf("%J\n", data);
    if (!fs.stdout.flush()) loop.end();
}

let aps = {};
function isAP(path) {
    return type(path) == "string" && match(path, /^hostapd\.[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/);
}
function attach(path) {
    if (aps[path]) return true;
    let dev = substr(path, 8), info;
    let sub = bus.subscriber(function(note) {
        let kind = note.type;
        if (kind != "sta-authorized" && kind != "disassoc") return 0;
        if (note.data.ifname == dev && info?.driver != "wired")
            send({kind, dev, mac:note.data.address, ssid:info?.ssid, frequency:info?.freq});
        return 0;
    });
    if (!sub || !sub.subscribe(path)) return false;
    aps[path] = sub;
    info = bus.call(path, "get_status", {});
    return true;
}

// 先监听对象增删再枚举已有热点, 覆盖启动期间的变化和同名接口重建.
let listener = bus.listener("ubus.object.*", function(event, data) {
    let path = data.path;
    if (!isAP(path)) return;
    if (event == "ubus.object.add") {
        if (!attach(path)) return loop.end();
    } else if (event == "ubus.object.remove" && aps[path]) {
        aps[path].remove();
        delete aps[path];
    } else return;
    send({kind:"refresh"});
});
if (!listener) exit(1);
let objects = bus.list();
if (!objects) exit(1);
for (let path in objects)
    if (isAP(path) && !attach(path)) exit(1);
// ubusd 退出时 uloop 可能已移除总线描述符, 但仍在等待父进程管道.
// 只向 ubusd 查询单个对象的注册信息, 即使尚无热点也能确认总线可用.
let interval = 30000, health;
health = loop.timer(interval, function() {
    if (!bus.list("hostapd") && bus.error(true) != ubus.STATUS_NOT_FOUND)
        return loop.end();
    health.set(interval);
});
if (!health) exit(1);
send({kind:"ready"});
loop.run();
`
