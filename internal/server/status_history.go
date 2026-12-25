package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func (a *api) statusHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) > 1 || len(query) == 1 && len(query["after"]) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var after int64
	if len(query) != 0 {
		after, err = strconv.ParseInt(query.Get("after"), 10, 64)
		if err != nil || after < 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	now := time.Now()
	points, err := a.db.StatusHistory(ctx, now, after)
	if err != nil {
		failure(w, err)
		return
	}
	var sensors []store.Temperature
	if a.runtime.Temperatures != nil {
		sensors = a.runtime.Temperatures(ctx)
	}
	writeJSON(w, struct {
		Time         int64               `json:"time"`
		Points       []store.StatusPoint `json:"points"`
		Temperatures []store.Temperature `json:"temperatures,omitempty"`
	}{now.Unix(), points, sensors})
}

// 面板启动时检查独立采样入口. 可重试故障接入系统恢复, 冲突由管理员确认.
func (a *api) recoverStatusHistory(ctx context.Context) bool {
	if a.runtime.ScheduleStatusHistory == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := a.runtime.ScheduleStatusHistory(ctx)
	blocked := errors.Is(err, openwrt.ErrCronConflict) || errors.Is(err, openwrt.ErrCronMissing) ||
		errors.Is(err, openwrt.ErrTrafficConfig)
	if !a.statusHistoryBlocked.Swap(blocked) && blocked {
		diagnostics.Warn(ctx, "status.schedule", "skipped", diagnostics.Reason("configuration"))
	}
	return err != nil && !blocked
}
