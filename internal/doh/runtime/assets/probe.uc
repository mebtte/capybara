// 用单调时钟测量 DNS 往返时间, 避免路由器校时影响结果.
function nowMs() {
    let t = clock(true);
    return t[0] * 1000 + int(t[1] / 1000000);
}

// 直连使用独立端口, 代理共用转发器端口并按回环地址选择服务商.
function endpoint(providers, i) {
    return providers[i].target ? ["127.0.1." + (i + 1), 19053] : ["127.0.0.1", 19553 + i];
}

// 固定 A 查询直接发给本地各 DoH 进程, 绕过 dnsmasq 缓存.
function question() {
    let n = clock(true)[1];
    return chr((n >> 8) & 255, n & 255, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0) +
        chr(7) + "example" + chr(3) + "com" + chr(0, 0, 1, 0, 1);
}

function validAnswer(q, reply) {
    // 响应须匹配事务 ID 和问题, 标准响应和 NXDOMAIN 均表明服务可达.
    return length(reply) >= length(q) && substr(reply, 0, 2) === substr(q, 0, 2) &&
        (ord(reply, 2) & 0xfa) === 0x80 && index([0, 3], ord(reply, 3) & 15) >= 0 &&
        substr(reply, 4, 2) === chr(0, 1) && substr(reply, 12, length(q)-12) === substr(q, 12);
}

// 代理探测使用独立的回环源地址, 转发器据此区分健康检查和 dnsmasq 查询.
function probeSocket(socket, addr, target) {
    if (!target) return socket.connect(addr[0], addr[1], {socktype: socket.SOCK_DGRAM});
    let s = socket.create(socket.AF_INET, socket.SOCK_DGRAM);
    if (!s) return null;
    if (s.bind("127.0.3.1", 0) && s.connect(addr[0], addr[1])) return s;
    s.close();
    return null;
}

function probe(providers) {
    let socket = require("socket"), pending = [], results = [], q = question();
    let start = nowMs();
    for (let i = 0; i < length(providers); i++) {
        let s = probeSocket(socket, endpoint(providers, i), providers[i].target);
        if (s && s.send(q) === length(q)) {
            push(pending, [s, socket.POLLIN, i]);
            push(results, { latencyMs: 0, reason: "timeout" });
        } else {
            if (s) s.close();
            push(results, { latencyMs: 0, reason: "network" });
        }
    }
    // 共享一个超时窗口, 防止故障时检查时间随服务商数量增长.
    while (length(pending)) {
        let remaining = start + 4000 - nowMs();
        if (remaining <= 0) break;
        let events = socket.poll(remaining, ...pending);
        if (!events) break;
        for (let item in events) {
            if (!item[1]) continue;
            let result = results[item[2]];
            let response = item[1] & socket.POLLIN ? item[0].recv(4096) : null;
            result.reason = response == null ? "network" : validAnswer(q, response) ? "" : "dns";
            if (!result.reason) result.latencyMs = max(1, nowMs() - start);
            item[0].close();
        }
        pending = filter(pending, item => results[item[2]].reason === "timeout");
        for (let item in pending) item[1] = socket.POLLIN;
    }
    for (let item in pending) item[0].close();
    for (let i = 0; i < length(results); i++)
        if (results[i].reason && providers[i].target) results[i].reason = "proxy";
    return results;
}
