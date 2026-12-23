const dir = "/var/run/capybara-doh/", statusFile = dir + "health.json";
const configFile = "/opt/capybara-doh/config.json";

function acquire() {
    let lock = fs.open(dir + "lock", "a");
    if (!lock || !lock.lock("x")) exit(1);
    return lock;
}

// fs.writefile 的第三个参数限制写入长度. 用 open 设置权限并检查完整写入和关闭结果.
function writeAll(path, data, mode) {
    let file = fs.open(path, "w", mode);
    if (!file) return false;
    let written = file.write(data);
    return file.close() && written === length(data);
}

// OpenWrt 将 serversfile 作为单文件挂载进 dnsmasq 的 jail, 因此保持 inode.
// 先标记待重载, 进程中断后即使内容已写入也会补发 HUP.
function publish(content) {
    let path = dir + "servers", pending = dir + "pending";
    let updated = fs.lstat(path);
    if (updated && updated.type !== "file") exit(1);
    if (fs.readfile(path) !== content) {
        if (updated && fs.writefile(pending, "1") !== 1) exit(1);
        if (!writeAll(path, content, 0644) || fs.readfile(path) !== content) exit(1);
    }
    if (!fs.lstat(pending)) return true;
    if (system("ubus call service signal '{\"name\":\"dnsmasq\",\"signal\":1}'", 3000)) return false;
    return fs.unlink(pending);
}

// 使用与服务一致的日志标签和有限的状态集合.
function logState(state) {
    let stamp = fs.popen("/bin/date -u -Iseconds", "r");
    if (!stamp) return;
    let date = trim(stamp.read("all"));
    if (stamp.close() || !date) return;
    let log = fs.popen("/usr/bin/logger -p user.info -t \"capybara[$$]\"", "w");
    if (!log) return;
    let entry = {time: date, module: "dns"};
    if (state === "running") {
        entry.level = "INFO"; entry.action = "dns.upstream"; entry.result = "recovered";
    } else if (state === "fallback") {
        entry.level = "WARN"; entry.action = "dns.fallback"; entry.result = "success";
    } else {
        entry.level = "ERROR"; entry.action = "dns.upstream"; entry.result = "failed";
    }
    log.write(sprintf("%J\n", entry));
    log.close();
}

function readHealth(generation) {
    let data = fs.readfile(statusFile);
    if (!data) return null;
    try {
        let last = json(data);
        if (last.generation === generation) return last;
    } catch (e) {}
    return null;
}

function record(generation, state, results, last, outage, checkedAt) {
    let now = time(), changed = !last || state !== last.state;
    let health = {generation, state, checkedAt: checkedAt ?? now, changedAt: changed ? now : last.changedAt, results, outage};
    // 采样每分钟一次, 连续故障时每 10 秒探测一次. 保存最近的轮次汇总和接口切换事件,
    // 用序号区分同一秒内的状态切换. refresh 沿用旧探测结果, 只记录回退状态.
    let prior = last && type(last.recent) === "array" && last.epoch && last.serial && last.checkedAt <= now;
    health.epoch = prior ? last.epoch : now;
    health.serial = prior ? last.serial + 1 : 1;
    health.recent = prior ? last.recent : [];
    let event = {at: now, state, changedAt: health.changedAt, check: checkedAt == null, successes: 0, latencyMs: 0};
    if (event.check) {
        for (let r in results) {
            if (r.reason !== "" || !(r.latencyMs > 0)) continue;
            event.successes++;
            event.latencyMs += r.latencyMs;
        }
    }
    push(health.recent, event);
    while (length(health.recent) > 16) shift(health.recent);
    let tmp = statusFile + ".new", data = sprintf("%J", health);
    // 清理旧版本中断留下的临时文件, 以当前权限重新创建.
    if (fs.lstat(tmp) && !fs.unlink(tmp)) exit(1);
    if (!writeAll(tmp, data, 0600) || !fs.rename(tmp, statusFile)) exit(1);
    if (changed && (last || state !== "running")) logState(state);
    return health;
}

function run(action) {
    let lock = acquire();
    if (action === "clear") {
        fs.unlink(dir + "active");
        fs.unlink(statusFile);
        fs.unlink(statusFile + ".new");
        return;
    }
    let snapshot = fs.readfile(configFile), cfg = json(snapshot);
    if (action === "refresh" && cfg.enabled !== true) return;
    if (cfg.enabled !== true || !length(cfg.providers)) exit(1);
    if (action === "prepare") {
        fs.unlink(statusFile);
        publish(route(cfg, false).content);
        if (fs.writefile(dir + "active", "1") !== 1) exit(1);
        return;
    }
    if (action === "refresh") {
        // 接口事件只重新选取已经进入回退阶段的 WAN DNS. 探测计数和时间由 watch 维护.
        if (!cfg.fallback || !fs.lstat(dir + "active")) return;
        let last = readHealth(cfg.generation);
        if (!last || last.outage !== true) return;
        let target = route(cfg, true);
        let state = publish(target.content) ? target.state : "failed";
        if (state !== last.state)
            record(cfg.generation, state, last.results, last, true, last.checkedAt);
        return;
    }
    if (action !== "watch") exit(1);
    lock.close();

    // procd 并行拉起所有进程, 给代理留出绑定回环端口的时间.
    sleep(500);
    let history = {failures: 0, ok: [], outage: false};
    while (true) {
        let start = nowMs(), results = probe(cfg.providers);
        observe(history, results);
        // 停用和切换配置期间, 旧探测结果随旧进程一起失效.
        lock = acquire();
        if (!fs.lstat(dir + "active") || fs.readfile(configFile) !== snapshot) return;
        let target = route(cfg, history.outage);
        let state = publish(target.content) ? target.state : "failed";
        record(cfg.generation, state, results, readHealth(cfg.generation), history.outage);
        lock.close();
        // 连续失败时加快复查. 故障期间每 30 秒重新核对 DoH 和系统 DNS.
        let period = history.failures && !history.outage ? 10000 : 30000;
        sleep(max(1, start + period - nowMs()));
    }
}
run(ARGV[0]);
