package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

// 只返回最近在线快照中的 MAC. 高频刷新只读取当期计数, 设备配置和历史仍随列表刷新.
func (a *api) deviceRates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	query := r.URL.Query()
	scope := query.Get("scope")
	if len(query) != 0 && (len(query) != 1 || len(query["scope"]) != 1 || scope != "trafficInternet" && scope != "trafficLAN") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	a.history.mu.Lock()
	macs := make([]string, 0, len(a.history.recent))
	for mac, row := range a.history.recent {
		if !row.since.IsZero() {
			macs = append(macs, mac)
		}
	}
	a.history.mu.Unlock()
	if len(macs) == 0 {
		writeJSON(w, map[string]traffic.Rate{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	rates, err := a.traffic.DeviceRates(ctx, a.router, a.db, macs, scope)
	if err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	}
	writeJSON(w, rates)
}

// 当期采样完成后立即响应, 每个历史周期分别提供可用状态.
func (a *api) deviceTraffic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	// 设备查询可能完成用户已确认的待重置操作.
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	query := r.URL.Query()
	mac := openwrt.DeviceMAC(query.Get("mac"))
	if mac == "" || len(query["mac"]) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	window, err := traffic.MeterWindow(r.Context(), a.router, a.db, mac)
	if err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	}
	if window != nil {
		writeJSON(w, struct {
			traffic.DeviceReports
			ArchiveIssue *archiveIssue `json:"archiveIssue,omitempty"`
		}{a.traffic.DeviceDetail(r.Context(), a.router, window, mac), a.archiveIssue(r.Context())})
		return
	}
	report, err := a.traffic.Report(r.Context(), a.router, mac)
	if err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(trafficResponse{report, a.archiveIssue(r.Context())})
}

type trafficResponse struct {
	traffic.Report
	ArchiveIssue *archiveIssue `json:"archiveIssue,omitempty"`
}
