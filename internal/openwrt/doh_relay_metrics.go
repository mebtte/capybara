package openwrt

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/doh"
)

const dohStatsSocket = "/var/run/capybara-proxy/" + model.RelaySocket

// 页面与定时采样共用同一来源选择. 原生计数完整时优先使用 dnsmasq.
// 需要补齐时, 同一轮的全部代理服务商使用同一份快照, 直连仍取原生计数.
func (c *Client) upstreamMetrics(ctx context.Context, settings dohSettings, results []doh.Result) (epoch string, update bool) {
	for i := range results {
		results[i].Queries, results[i].Errors = nil, nil
	}
	c.dohMetrics(ctx, settings.Providers, results)
	for i, p := range settings.Providers {
		if p.Target == "" || results[i].Queries != nil && results[i].Errors != nil {
			continue
		}
		// 老脚本未绑定探测专用地址, 需先通过 DoH 配置事务升级再采信转发器计数.
		if settings.Assets[dohMonitor] != dohMonitorRevision {
			return "", true
		}
		stats := readRelayStats(ctx, c.dohPath(dohStatsSocket))
		return applyRelayStats(settings, results, stats), false
	}
	return "", false
}

func readRelayStats(ctx context.Context, path string) model.RelayStats {
	st, err := os.Lstat(path)
	if err != nil || st.Mode() != os.ModeSocket|0600 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return model.RelayStats{}
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return model.RelayStats{}
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	var stats model.RelayStats
	body, err := io.ReadAll(io.LimitReader(conn, 4097))
	if err != nil || len(body) > 4096 || json.Unmarshal(body, &stats) != nil {
		return model.RelayStats{}
	}
	return stats
}

func applyRelayStats(s dohSettings, results []doh.Result, stats model.RelayStats) string {
	if stats.Generation != s.Generation || stats.Epoch == "" || len(stats.Epoch) > 64 ||
		len(stats.Counters) != len(s.Providers) || len(results) != len(s.Providers) {
		return ""
	}
	for _, v := range stats.Counters {
		if v.Errors > v.Queries {
			return ""
		}
	}
	for i, p := range s.Providers {
		if p.Target != "" {
			count := &stats.Counters[i]
			results[i].Queries, results[i].Errors = &count.Queries, &count.Errors
		}
	}
	return stats.Epoch
}
