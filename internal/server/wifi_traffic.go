package server

import (
	"context"
	"net/http"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

type wifiResponse struct {
	openwrt.WiFiConfig
	traffic.WiFiUsage
}

// 写入后复用配置回读建立新接口的基准. 时间或历史暂不可用时仍返回热点及网卡.
func (a *api) wifiResponse(r *http.Request, cfg openwrt.WiFiConfig) wifiResponse {
	response := wifiResponse{WiFiConfig: cfg}
	if len(cfg.Traffic) == 0 {
		return response
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	now, err := a.router.LocalTime(ctx)
	if err != nil {
		return response
	}
	if r.Method != http.MethodGet {
		_ = traffic.CaptureWiFiChange(ctx, a.db, now, cfg)
	}
	response.WiFiUsage, _ = traffic.WiFiReports(ctx, a.db, now, cfg)
	return response
}
