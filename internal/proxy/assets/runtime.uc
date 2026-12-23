function syncNetwork(action) {
    let lock = fs.open(runDir + "/lock", "a");
    if (!lock || !lock.lock("x")) exit(1);
    let current = runDir + "/config.json", stamp = runDir + "/applied";
    let dns = runDir + "/dns.json", helper = runDir + "/relay";
    let nodeDNS = runDir + "/node-dns.json";
    if (action === "start" || action === "stop") {
        fs.unlink(runDir + "/dns.ready");
        fs.unlink(runDir + "/node-dns.result");
    }
    if (action === "stop") {
        fs.unlink(runDir + "/active");
        applyBatch([], {macs:[]}, false, false, []);
        proxyRoutes(false);
        meterStop();
        fs.unlink(stamp);
        fs.unlink(current);
        fs.unlink(dns);
        fs.unlink(nodeDNS);
        fs.unlink(helper);
        return;
    }
    if (action !== "start" && !fs.lstat(runDir + "/active")) exit(action == "reload" ? 1 : 0);
    let conf = json(fs.readfile(root + "/config.json"));
    if (!conf.enabled) exit(action == "reload" || action == "start" ? 1 : 0);
    // 二进制切换由 procd 重启完成. 监控事件等待对应的服务实例接手.
    if (action !== "start" && (fs.readfile(helper) || "") !== (conf.relay || "")) exit(1);
    let cfg = require("uci").cursor();
    if (!cfg.load("/etc/config/firewall")) exit(1);
    let bus = require("ubus").connect(null, 2);
    let nets = bus?.call("network.interface","dump",{})?.interface;
    if (type(nets) !== "array") exit(1);
    let env = proxyDevices(cfg, nets);
    let neighbors = length(conf.devices) ? query("/sbin/ip neigh show") : "";
    if (neighbors == null) exit(1);
    let sources = proxySources(conf.devices, env.devices, neighbors, fs.readfile("/tmp/dhcp.leases") || "", time());
    let ports = sort(keys(env.devices)), wan = sort(env.wan);
    // 订阅初始化发生在内核重载期间, 提前发布独立的解析策略. 续租时单独刷新 WAN DNS.
    if (conf.nodeDNS?.enabled) {
        if (!conf.relay) exit(1);
        let servers = conf.nodeDNS.fallback ? wanDNS(nets, wan) : [];
        let policy = sprintf("%J", {config:conf.nodeDNS, wan:servers});
        if (fs.readfile(nodeDNS) !== policy) {
            save(nodeDNS, policy);
            fs.unlink(runDir + "/node-dns.result");
        }
    } else if (fs.lstat(nodeDNS)) {
        if (!fs.unlink(nodeDNS)) exit(1);
        fs.unlink(runDir + "/node-dns.result");
    }
    // 旧版事务恢复时仍由旧模板中的 Mihomo 监听公网 DNS.
    sources.relay = !!conf.relay;
    let local = sources.relay && length(sources.macs) ? localDNSDomains(cfg) : [];
    let snapshot = sprintf("%J",[ports,wan,sources,conf.template,local]);
    let force = action !== "watch" || fs.readfile(stamp) !== snapshot;
    if (!force && (!fs.lstat(runDir + "/meter.helper") || fs.lstat(runDir + "/meter.ready"))) return;

    let main = json(fs.readfile(root + "/template.json"));
    // 断电后可能留下不同版本的模板和设备设置, 只允许存在于该模板的完整目标.
    for (let row in conf.devices || [])
        if (row.mode !== "direct" && !main["sub-rules"][row.mode + "-" + row.target]) exit(1);
    if (sources.relay) {
        if (!match(conf.relay, /^[0-9a-f]{64}$/) || !main["x-dns-egress"]) exit(1);
        for (let row in conf.devices || [])
            if (row.mode !== "direct" && !main["x-dns-egress"][row.target]) exit(1);
    } else if (main["x-dns-egress"]) exit(1);
    main.rules = [...sources.rules, ...main.rules];
    let content = meterPrepare(conf, main, sources), changed = fs.readfile(current) !== content;
    let starting = action === "start";
    proxyRoutes(true);
    if (starting || changed || action === "reload" || !fs.lstat(stamp)) {
        fs.unlink(stamp);
        // 切换地址映射时先保护受影响设备, 内核接受新配置后再放行对应的 MAC 和地址.
        applyBatch(ports,sources,true,true,wan);
        if (changed) save(current, content);
        if (!starting && !reloadCore(conf.secret)) exit(2);
    }
    // 在恢复转发前发布本次地址与出口的同一份快照, 避免重载期间混用设备策略.
    if (sources.relay) {
        // 编辑订阅地址或分组成员后出口 ID 可能相同, 模板变化仍须重建解析连接池.
        let policy = sprintf("%J", {
            template:conf.template, clients:sources.clients, egress:main["x-dns-egress"], local,
            direct:conf.rules?.direct || [], proxy:conf.rules?.proxy || [], secret:conf.secret
        });
        if (fs.readfile(dns) !== policy) save(dns, policy);
        if (starting) save(helper, conf.relay);
    } else {
        fs.unlink(dns);
        fs.unlink(helper);
    }
    applyBatch(ports,sources,false,true,wan);
    save(stamp, snapshot);
    if (starting) save(runDir + "/active","v1");
}
