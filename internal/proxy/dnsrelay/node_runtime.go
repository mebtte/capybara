package dnsrelay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"time"

	"capybara/internal/doh"
)

var nodeAddress = netip.MustParseAddr("127.0.2.1")

// 节点与订阅使用单独的回环地址. 启动和热重载期间也要能查询,
// 此时设备转发策略的 applied 标记尚未发布.
type nodeRuntime struct {
	dir    string
	mu     sync.Mutex
	file   os.FileInfo
	policy *nodePolicy
	result string
}

func (n *nodeRuntime) ready() error {
	return os.WriteFile(n.dir+"/dns.ready", []byte("1"), 0600)
}

func (n *nodeRuntime) close() {
	if n.policy != nil {
		n.policy.close()
	}
	os.Remove(n.dir + "/dns.ready")
}

func (n *nodeRuntime) current(before os.FileInfo) bool {
	after, err := os.Stat(n.dir + "/node-dns.json")
	return err == nil && unchanged(before, after)
}

func (n *nodeRuntime) load() (*nodePolicy, os.FileInfo) {
	n.mu.Lock()
	defer n.mu.Unlock()
	path := n.dir + "/node-dns.json"
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil
	}
	if unchanged(info, n.file) {
		return n.policy, info
	}
	var settings struct {
		Config doh.Config
		WAN    []string
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &settings) != nil || !n.current(info) {
		return nil, nil
	}
	cfg := settings.Config
	if !cfg.Enabled || !cfg.Valid() {
		return nil, nil
	}
	for _, provider := range cfg.Providers {
		if provider.Target != "" {
			return nil, nil
		}
	}
	p := &nodePolicy{strategy: cfg.Strategy}
	var pools []*http.Transport
	for _, provider := range cfg.Providers {
		// 按原主机名校验证书, 只用服务商自己的引导地址. RoundTrip 保持直连且禁止跳转.
		pool := &http.Transport{
			DialContext:       doh.DirectDialer(provider.Bootstrap),
			ForceAttemptHTTP2: true, DisableCompression: true, IdleConnTimeout: 60 * time.Second,
			MaxConnsPerHost: 8, MaxResponseHeaderBytes: 16384,
		}
		pools = append(pools, pool)
		endpoint := upstream{url: provider.URL}
		p.servers = append(p.servers, func(ctx context.Context, packet []byte) []byte {
			return endpoint.query(ctx, pool, packet)
		})
	}
	p.close = func() {
		for _, pool := range pools {
			pool.CloseIdleConnections()
		}
	}
	if cfg.Fallback && len(settings.WAN) > 0 {
		p.wan = func(ctx context.Context, packet []byte) []byte {
			servers := currentWAN(settings.WAN)
			// 等待 DoH 超时期间管理员可能已关闭回退或 WAN 已续租.
			if !n.current(info) {
				return nil
			}
			return queryWAN(ctx, servers, packet)
		}
	}
	if n.policy != nil {
		n.policy.close()
	}
	n.file, n.policy, n.result = info, p, ""
	return p, info
}

func (n *nodeRuntime) query(ctx context.Context, packet []byte) []byte {
	h, q, ok := question(packet)
	if !ok || h.Response {
		return nil
	}
	policy, file := n.load()
	if policy == nil {
		return failure(h, q)
	}
	answer, result := policy.resolve(ctx, packet, h, q)
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.current(file) {
		return failure(h, q)
	}
	// 只在状态变化时写入内存文件系统, 只记录最近的解析方式.
	if result != n.result {
		path := n.dir + "/node-dns.result"
		if os.WriteFile(path+".new", []byte(result), 0600) == nil && os.Rename(path+".new", path) == nil {
			n.result = result
		}
	}
	return answer
}
