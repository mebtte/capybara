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
	routes              map[int]dohRoute
}

// 系统 DoH 与设备分流有各自的连接池. 出口成员或服务商配置变更时,
// 根据原子发布的文件重新建立隧道, 避免同一 URL 复用先前出口.
func (d *dohRuntime) route(index int, settingsFile, stamp os.FileInfo) dohRoute {
	d.mu.Lock()
	defer d.mu.Unlock()
	if unchanged(settingsFile, d.settings) && unchanged(stamp, d.applied) {
		return d.routes[index]
	}
	var cfg doh.Config
	data, err := os.ReadFile(d.config)
	if err != nil || json.Unmarshal(data, &cfg) != nil || !cfg.Enabled || !cfg.Valid() {
		return dohRoute{}
	}
	var proxy struct{ Secret string }
	data, err = os.ReadFile(d.dir + "/dns.json")
	if err != nil || json.Unmarshal(data, &proxy) != nil || proxy.Secret == "" {
		return dohRoute{}
	}
	for _, route := range d.routes {
		route.client.CloseIdleConnections()
	}
	d.routes = make(map[int]dohRoute)
	for i, p := range cfg.Providers {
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
	d.settings, d.applied = settingsFile, stamp
	return d.routes[index]
}

func (d *dohRuntime) query(ctx context.Context, index int, packet []byte) []byte {
	h, q, ok := question(packet)
	if !ok || h.Response {
		return nil
	}
	before, err := os.Stat(d.config)
	stamp, e := os.Stat(d.dir + "/applied")
	if _, activeErr := os.Stat(d.active); err != nil || e != nil || activeErr != nil {
		return failure(h, q)
	}
	route := d.route(index, before, stamp)
	if route.client != nil {
		resp := route.remote.query(ctx, route.client, packet)
		current, _ := os.Stat(d.config)
		after, _ := os.Stat(d.dir + "/applied")
		if _, ok := validReply(resp, h, q); ok && unchanged(before, current) && unchanged(stamp, after) {
			return resp
		}
	}
	// 此处只处理单家上游. 由 dnsmasq 与系统 DoH 监控统一执行用户选定的故障策略.
	return failure(h, q)
}
