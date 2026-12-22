// mark 仅用于来自 LAN 的透明代理包. 与管理入口的 0x40000000 独立, 保留其它位.
// TProxy 保留原目的地址, 先于 fw4 的管理端口过滤放行已接管的网络流量.
const proxyMark = "0x20000000";
const inputComment = "cb-proxy-input-v1";
function proxyBatch(ports, sources, protect, up, handles, wan) {
    let out = "destroy table inet capybara_proxy\n";
    for (let handle in handles)
        out += sprintf("delete rule inet fw4 input handle %d\n", handle);
    if (!up) return out;
    let body = "";
    for (let port in [...ports, ...wan])
        if (!match(port, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/)) exit(1);
    if (length(ports) && length(wan) && length(sources.macs)) {
        let ingress = 'iifname { "' + join('", "', ports) + '" } ether saddr { ' + join(", ",sources.macs) + ' }';
        body += ' chain select_device {\n';
        // 本机 53 先于局域网豁免处理. 仅已核实的 MAC 与 IP 配对可使用独立 DNS.
        if (sources.relay) {
            let local = 'meta l4proto { tcp, udp } th dport 53 fib daddr type local ';
            if (!protect) {
                for (let family in ["ip","ip6"]) {
                    let pairs = family === "ip" ? sources.v4 : [...sources.v6, ...sources.link];
                    if (length(pairs))
                        body += '  ether saddr . ' + family + ' saddr { ' + join(', ', pairs) + ' } ' +
                            local + 'meta mark set meta mark | ' + proxyMark + ' accept\n';
                }
            }
            body += '  ' + local + 'drop\n';
        }
        body += '  fib daddr type != unicast return\n';
        body += '  ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/3 } return\n';
        body += '  ip6 daddr { ::/128, ::1/128, fc00::/7, fe80::/10, ff00::/8 } return\n';
        body += '  fib daddr oifname != { "' + join('", "',wan) + '" } return\n';
        // 新地址首次出现时, 先等待 IP 规则提交. 防止已分配代理的设备误用直连.
        if (!protect) {
            for (let family in ["ip","ip6"]) {
                let pairs = family === "ip" ? sources.v4 : sources.v6;
                if (!length(pairs)) continue;
                let test = '  ether saddr . ' + family + ' saddr { ' + join(', ',pairs) + ' } ';
                let mark = 'meta mark set meta mark | ' + proxyMark + ' accept\n';
                body += test + 'meta l4proto { tcp, udp } th dport 53 ' + mark;
                body += test + 'meta l4proto { tcp, udp } tproxy ' + family + ' to :19092 ' + mark;
            }
            // 临时 IPv6 地址可能还在邻居表之外. 仅向源路由与入接口相符的设备限速回送
            // 不可达消息, 触发系统执行邻居发现, 下一轮按确认过的 MAC 和地址加载规则.
            body += '  fib saddr . iif oif exists fib saddr type unicast limit rate 10/second burst 20 packets reject with icmpx type no-route\n';
        }
        body += '  drop\n }\n';
        body += ' chain intercept {\n  type filter hook prerouting priority -145; policy accept;\n';
        body += '  ' + ingress + ' meta l4proto { tcp, udp } jump select_device\n }\n';
        // 本机和公网的标准 DNS 查询共用转发器. 其它局域网 DNS 服务器保留原路径.
        body += ' chain dns {\n  type nat hook prerouting priority -105; policy accept;\n';
        body += '  meta mark & ' + proxyMark + ' != 0 meta l4proto { tcp, udp } th dport 53 redirect to :19053\n }\n';
        let allow = 'insert rule inet fw4 input ' + ingress + ' meta mark & ' + proxyMark + ' != 0 ';
        out += allow + 'fib daddr type != local accept comment "' + inputComment + '"\n';
        out += allow + 'ct status dnat meta l4proto { tcp, udp } th dport 19053 accept comment "' + inputComment + '"\n';
    }
    // 先于启动核心加载保护, 禁止外部直连代理的监听端口或复用 DNS 解析服务.
    return out + 'table inet capybara_proxy {\n chain cb_proxy_v1 { }\n' + body +
        ' chain guard {\n  type filter hook input priority -50; policy accept;\n' +
        '  iifname != "lo" meta mark & ' + proxyMark + ' == 0 meta l4proto { tcp, udp } th dport { 19053, 19091, 19092 } drop\n }\n}\n';
}

function applyBatch(ports, sources, protect, up, wan) {
    let old = query("/usr/sbin/nft -n list table inet capybara_proxy 2>/dev/null");
    if (old == null) {
        let tables = query("/usr/sbin/nft list tables inet");
        if (tables == null || index(tables, "table inet capybara_proxy\n") >= 0) exit(1);
    } else if (index(old,"chain cb_proxy_v1 ") < 0) exit(3);
    let fw = query("/usr/sbin/nft -a -n list chain inet fw4 input 2>/dev/null"), handles = [];
    if (!fw && up) exit(1);
    for (let line in split(fw || "", "\n")) if (index(line, 'comment "' + inputComment + '"') >= 0) {
        let h = match(line, /# handle ([0-9]+)$/);
        if (!h || index(line, proxyMark) < 0) exit(3);
        push(handles, int(h[1]));
    }
    if (!up && !old && !length(handles)) return;
    let batch = proxyBatch(ports, sources, protect, up, handles, wan);
    let nft = fs.popen("/usr/sbin/nft -f -", "w");
    if (!nft || nft.write(batch) !== length(batch) || nft.close() !== 0) exit(1);
}
