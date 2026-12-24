package dnsrelay

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	filter "capybara/internal/dnsrules/runtime"
	"capybara/internal/layout"
)

// 两个运行时文件都原子替换. 每次新请求先核对配置 inode, 旧出口连接池随之释放.
type runtime struct {
	root, dir     string
	mu            sync.Mutex
	config, rules os.FileInfo
	current       *resolver
	closeIdle     []func()
	cn            func(string) bool
	retry         time.Time
}

func unchanged(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.ModTime() == b.ModTime() && a.Size() == b.Size()
}

func (rt *runtime) configure(info os.FileInfo) error {
	b, err := os.ReadFile(rt.dir + "/dns.json")
	if err != nil {
		return err
	}
	var s settings
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	r := &resolver{
		ruleSocket: filepath.Join(rt.dir, "../capybara-dns", filter.Socket),
		clients:    make(map[netip.Addr]string), local: domainSet(s.Local, true),
		direct: domainSet(s.Direct, false), proxy: domainSet(s.Proxy, false),
		system: systemDNS, exits: map[string]exchange{},
		empty: func(ctx context.Context, target string) bool { return groupEmpty(ctx, s.Secret, target) },
	}
	var closers []func()
	for id, address := range s.Egress {
		ip, err := netip.ParseAddr(address)
		if err != nil || !ip.Is4() || !ip.IsLoopback() || address == "127.0.0.1" {
			return errors.New("代理 DNS 出口地址异常")
		}
		send, closeIdle := remote(net.IP(ip.AsSlice()), providers, nil)
		r.exits[id] = send
		closers = append(closers, closeIdle)
	}
	for address, rule := range s.Clients {
		ip, err := netip.ParseAddr(address)
		mode, target, ok := strings.Cut(rule, "-")
		if err != nil || !ok || (mode != "smart" && mode != "global") || r.exits[target] == nil {
			return errors.New("代理 DNS 设备地址异常")
		}
		r.clients[ip] = rule
	}
	for _, closeIdle := range rt.closeIdle {
		closeIdle()
	}
	rt.config, rt.current, rt.closeIdle = info, r, closers
	return nil
}

// 只在智能分流需要时加载当前内核的域名库. 临时读写失败沿用上次有效规则.
func (rt *runtime) snapshot(ctx context.Context, addr netip.Addr) (*resolver, func(string) bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	info, err := os.Stat(rt.dir + "/dns.json")
	if err != nil || (!unchanged(info, rt.config) && rt.configure(info) != nil) {
		return nil, nil
	}
	if strings.HasPrefix(rt.current.clients[addr], "smart-") && !time.Now().Before(rt.retry) {
		path := rt.root + "/data/domain-cn.mrs"
		file, err := os.Stat(path)
		if err == nil && !unchanged(file, rt.rules) {
			timeout, cancel := context.WithTimeout(ctx, 4*time.Second)
			cn, err := loadDomains(timeout, rt.root+"/mihomo", path)
			cancel()
			if err == nil {
				rt.cn, rt.rules = cn, file
			} else {
				rt.retry = time.Now().Add(10 * time.Second)
			}
		}
	}
	return rt.current, rt.cn
}

func (rt *runtime) query(ctx context.Context, ip netip.Addr, packet []byte) []byte {
	// 重载时先撤下 applied, 内核接受新映射后才重新开放, 跨版本响应直接丢弃.
	stamp, err := os.Stat(rt.dir + "/applied")
	if err != nil {
		return nil
	}
	r, cn := rt.snapshot(ctx, ip)
	if r == nil {
		return nil
	}
	resp := r.resolve(ctx, ip, packet, cn)
	end, _ := os.Stat(rt.dir + "/applied")
	if !unchanged(stamp, end) {
		return nil
	}
	return resp
}

// 代理和 DoH 可以分步迁移. 旧目录已存在时沿用它直至原子交换,
// 交换后兼容链接会继续指向同一份配置. 运行状态仍由 /var/run 提供.
func dohConfigPath(root string) string {
	parent := filepath.Dir(root)
	current := filepath.Join(parent, filepath.Base(layout.DoH))
	legacy := filepath.Join(parent, filepath.Base(layout.LegacyDoH))
	if prefix, ok := strings.CutSuffix(root, layout.Proxy); ok {
		legacy = filepath.Join(prefix, layout.LegacyDoH)
	}
	if layout.TrustedDir(legacy) && !layout.TrustedDir(current) {
		return filepath.Join(legacy, "config.json")
	}
	return filepath.Join(current, "config.json")
}

func RunAt(ctx context.Context, root, dir string) error {
	rt := &runtime{root: root, dir: dir}
	providers := &dohRuntime{
		config: dohConfigPath(root),
		active: filepath.Join(dir, "../capybara-doh/active"), dir: dir,
	}
	return serve(ctx, "[::]:19053", rt.query, providers)
}
