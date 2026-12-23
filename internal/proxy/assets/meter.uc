// 只使用当前模板指定的同版转发器. 旧模板回滚时继续走原出口.
function meterPrepare(conf, main, sources) {
    let content = sprintf("%J", main);
    if (!main["x-meter"] || main["x-meter"] !== conf.relay) return content;
    let names = {};
    for (let s in conf.subscriptions || []) names[s.id] = s.name;
    save(runDir + "/meter.in", sprintf("%J", {
        config:main, names, template:conf.template, pairs:[...sources.v4, ...sources.v6]
    }));
    save(runDir + "/meter.helper", conf.relay);
    let status = system(root + "/dnsrelay-" + conf.relay + " meter-prepare " + runDir);
    fs.unlink(runDir + "/meter.in");
    let next = status === 0 && fs.readfile(runDir + "/meter.out");
    fs.unlink(runDir + "/meter.out");
    if (next) return next;
    // 计数表或策略路由冲突时继续使用原代理配置, 由网络监控重试.
    fs.unlink(runDir + "/meter.ready");
    return content;
}
function meterStop() {
    let hash = fs.readfile(runDir + "/meter.helper");
    if (hash && match(hash, /^[0-9a-f]{64}$/) && system(root + "/dnsrelay-" + hash + " meter-stop " + runDir)) exit(1);
    for (let name in ["helper", "in", "out", "ready", "partial"]) fs.unlink(runDir + "/meter." + name);
}
