package dnsrelay

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

var probeAddress = netip.MustParseAddr("127.0.3.1")

// 同一台路由器的 dnsmasq 和健康检查通过 127.0.1.1-8 区分服务商.
// 只接受回环来源, LAN 设备仍按各自的地址和分流策略处理.
func providerIndex(peer, dst netip.Addr) int {
	if peer.IsLoopback() && dst.Is4() {
		ip := dst.As4()
		if ip[0] == 127 && ip[1] == 0 && ip[2] == 1 && ip[3] >= 1 && ip[3] <= 8 {
			return int(ip[3]) - 1
		}
	}
	return -1
}

type dohRoute struct {
	remote upstream
	client *http.Transport
}

type dohRuntime struct {
	config, active, dir string
	mu                  sync.Mutex
	settings, applied   os.FileInfo
	providers           []doh.Provider
	routes              map[int]dohRoute
	totals              model.RelayStats
}

// 持锁核对配置. 每次替换配置文件时重新建基线, 单独重载代理沿用原计数.
func (d *dohRuntime) load(settingsFile os.FileInfo) bool {
	if unchanged(settingsFile, d.settings) {
		return true
	}
	var cfg struct {
		doh.Config
		Generation string
	}
	data, err := os.ReadFile(d.config)
	if err != nil || json.Unmarshal(data, &cfg) != nil || !cfg.Enabled || !cfg.Valid() {
		return false
	}
	current, _ := os.Stat(d.config)
	if !unchanged(settingsFile, current) {
		return false
	}
	d.settings, d.providers, d.applied = settingsFile, cfg.Providers, nil
	d.totals = model.RelayStats{Generation: cfg.Generation, Epoch: rand.Text(), Counters: make([]model.DoHCounter, len(cfg.Providers))}
	return true
}

// 系统 DoH 与设备分流有各自的连接池. 出口成员或服务商配置变更时,
// 根据原子发布的文件重新建立隧道, 避免同一 URL 复用先前出口.
func (d *dohRuntime) route(index int, settingsFile, stamp os.FileInfo) dohRoute {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.load(settingsFile) || stamp == nil {
		return dohRoute{}
	}
	if unchanged(stamp, d.applied) {
		return d.routes[index]
	}
	var proxy struct{ Secret string }
	data, err := os.ReadFile(d.dir + "/dns.json")
	if err != nil || json.Unmarshal(data, &proxy) != nil || proxy.Secret == "" {
		return dohRoute{}
	}
	for _, route := range d.routes {
		route.client.CloseIdleConnections()
	}
	d.routes = make(map[int]dohRoute)
	for i, p := range d.providers {
		if p.Target == "" {
			continue
		}
		// 固定本机 CONNECT 入口. TLS 使用服务商原域名验证证书, 由所选出口解析地址.
		d.routes[i] = dohRoute{upstream{url: p.URL}, &http.Transport{
			Proxy:             http.ProxyURL(doh.ProxyURL(proxy.Secret, p.Target)),
			ForceAttemptHTTP2: true, IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 6,
			DisableCompression: true, MaxResponseHeaderBytes: 16384,
		}}
	}
	d.applied = stamp
	return d.routes[index]
}

// 采样与请求沿用同一份配置, 即使还没有设备查询也能提供真实的零计数.
func (d *dohRuntime) stats() model.RelayStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	settings, err := os.Stat(d.config)
	_, activeErr := os.Stat(d.active)
	_, appliedErr := os.Stat(d.dir + "/applied")
	if err != nil || activeErr != nil || appliedErr != nil || !d.load(settings) || d.totals.Generation == "" {
		return model.RelayStats{}
	}
	result := d.totals
	result.Counters = slices.Clone(result.Counters)
	return result
}

// 收到结果时同时更新查询数和失败数. 配置切换前发出的请求只属于原代次.
func (d *dohRuntime) record(settings os.FileInfo, index int, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !unchanged(settings, d.settings) || index < 0 || index >= len(d.providers) || d.providers[index].Target == "" {
		return
	}
	counter := &d.totals.Counters[index]
	counter.Queries++
	if !ok {
		counter.Errors++
	}
}

func (d *dohRuntime) query(ctx context.Context, peer netip.Addr, index int, packet []byte) []byte {
	h, q, ok := question(packet)
	if !ok || h.Response {
		return nil
	}
	before, err := os.Stat(d.config)
	stamp, _ := os.Stat(d.dir + "/applied")
	if _, activeErr := os.Stat(d.active); err != nil || activeErr != nil {
		return failure(h, q)
	}
	// 健康检查使用专用回环源地址, 设备对同一探测域名的查询照常计入.
	success := false
	if peer != probeAddress {
		defer func() { d.record(before, index, success) }()
	}
	route := d.route(index, before, stamp)
	if route.client != nil {
		resp := route.remote.query(ctx, route.client, packet)
		current, _ := os.Stat(d.config)
		after, _ := os.Stat(d.dir + "/applied")
		if answer, ok := validReply(resp, h, q); ok && unchanged(before, current) && unchanged(stamp, after) {
			success = answer.RCode == dnsmessage.RCodeSuccess || answer.RCode == dnsmessage.RCodeNameError
			return resp
		}
	}
	// 此处只处理单家上游. 由 dnsmasq 与系统 DoH 监控统一执行用户选定的故障策略.
	return failure(h, q)
}
