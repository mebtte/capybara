// 本地域名由 dnsmasq 统一处理. 主机记录按全名匹配, 分域转发和本地域覆盖其子域.
function localDNSDomains(cfg) {
    let names = {}, hosts = {}, leases = {}, instances = {};
    function add(raw, suffix) {
        if (type(raw) !== "string") return;
        let name = lc(replace(trim(raw), /\.$/, ""));
        if (suffix) name = replace(name, /^(\*\.|\.)/, "");
        if (!length(name) || length(name) > 253 || match(name, /(^|\.)[0-9]+$/)) return;
        for (let label in split(name, "."))
            if (!match(label, /^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$/)) return;
        names[(suffix ? "+." : "") + name] = true;
    }
    function list(value) {
        return type(value) === "array" ? value : split(value || "", /[ \t]+/);
    }
    function zones(value) {
        // /corp.example/dev.example/192.168.1.2 只取两个域. 默认上游及 /#/ 交给目标出口.
        if (index(value, "/") !== 0) return;
        let parts = split(value, "/");
        for (let i = 1; i < length(parts) - 1; i++) add(parts[i], true);
    }
    for (let name in ["localhost","lan","local","home.arpa","in-addr.arpa","ip6.arpa"]) add(name, true);
    add(fs.readfile("/proc/sys/kernel/hostname", 256));
    if (cfg.load("/etc/config/dhcp")) {
        cfg.foreach("dhcp", "dnsmasq", function(s) {
            if (match(s.disabled || "", /^(1|on|yes|true)$/i) || (s.port && s.port !== "53")) return;
            instances[s[".name"]] = true;
            add(s.domain, true);
            for (let field in ["local","server","address"])
                for (let value in list(s[field])) zones(value);
            if (!match(s.nohosts || "", /^(1|on|yes|true)$/i)) hosts["/etc/hosts"] = true;
            for (let field in ["addnhosts","hostsdir"])
                for (let path in list(s[field])) hosts[path] = true;
            leases[s.leasefile || "/tmp/dhcp.leases"] = true;
        });
        cfg.foreach("dhcp", null, function(s) {
            if (s.instance && !instances[s.instance]) return;
            let kind = s[".type"];
            if (kind === "host" && s.enable === "0") return;
            if (index(["domain","hostrecord","host","cname"], kind) < 0) return;
            for (let value in list(kind === "cname" ? s.cname : s.name))
                for (let name in split(value, ",")) add(name);
        });
    }
    if (!length(keys(instances))) {
        hosts["/etc/hosts"] = true;
        leases["/tmp/dhcp.leases"] = true;
    }

    // 限制监控进程每轮读取量. 设备上报的租约只补充短名, 防止伪造公网域名绕过代理解析.
    let remaining = 1024 * 1024, files = 128, now = time();
    function read(path, lease) {
        if (index(path, "/") !== 0 || files <= 0 || remaining <= 0) return;
        let stat = fs.stat(path);
        if (stat?.type !== "file" || stat.size > remaining) return;
        files--;
        let data = fs.readfile(path, remaining + 1) || "";
        remaining -= length(data);
        if (remaining < 0) return;
        for (let row in split(data, "\n")) {
            let fields = split(trim(split(row, "#")[0]), /[ \t]+/);
            if (lease) {
                if (length(fields) >= 4 && match(fields[0], /^[0-9]+$/) &&
                    (int(fields[0]) === 0 || int(fields[0]) > now) && iptoarr(fields[2]) &&
                    index(fields[3], ".") < 0) add(fields[3]);
            } else if (length(fields) >= 2 && iptoarr(fields[0])) {
                for (let i = 1; i < length(fields); i++) add(fields[i]);
            }
        }
    }
    for (let path in keys(leases)) read(path, true);
    for (let path in keys(hosts)) {
        if (index(path, "/") !== 0) continue;
        if (fs.stat(path)?.type !== "directory") read(path, false);
        else for (let item in fs.lsdir(path) || []) {
            if (files <= 0 || remaining <= 0) break;
            if (!match(item, /^\.|~$/)) read(path + "/" + item, false);
        }
    }
    return sort(keys(names));
}
