const fs = require("fs");

// 故障计数按整轮, 恢复计数按服务商. 轮流成功的两个上游仍需各自确认稳定.
function observe(history, results) {
    let available = false, stable = false;
    for (let i = 0; i < length(results); i++) {
        let ok = results[i].reason === "";
        if (ok && history.ok[i]) stable = true;
        history.ok[i] = ok;
        if (ok) available = true;
    }
    history.failures = available ? 0 : history.failures + 1;
    if (history.failures >= 3) history.outage = true;
    if (stable) history.outage = false;
}

// 仅在故障期间读取当前 WAN 下发的地址. 原来只用显式上游时保留该范围.
function originalServers(original) {
    let servers = [];
    for (let address in original.server || []) {
        if (match(address, /^[A-Za-z0-9:._%#@-]+$/)) push(servers, address);
    }
    if (index(["1", "on", "true", "yes"], lc(original.noresolv || "")) >= 0) return servers;
    let path = original.resolvfile || "/tmp/resolv.conf.d/resolv.conf.auto";
    for (let line in split(fs.readfile(path) || "", "\n")) {
        let part = match(trim(line), /^nameserver[ \t]+([0-9a-fA-F.:]+)(%[A-Za-z0-9._-]+)?([ \t]|$)/);
        if (!part) continue;
        let ip = iptoarr(part[1]);
        if (!ip || (length(ip) === 4 && ip[0] === 127)) continue;
        let address = arrtoip(ip);
        if (index(["::1", "::", "0.0.0.0"], address) >= 0) continue;
        address += part[2] || "";
        if (index(servers, address) < 0) push(servers, address);
    }
    return servers;
}

function route(cfg, outage) {
    let servers = [];
    if (outage) {
        if (cfg.fallback) servers = originalServers(cfg.original);
    } else {
        for (let i = 0; i < length(cfg.providers); i++)
            push(servers, join("#", endpoint(cfg.providers, i)));
    }
    return {
        state: !outage ? "running" : length(servers) ? "fallback" : "failed",
        content: join("\n", map(servers, value => "server=" + value)) + "\n"
    };
}
