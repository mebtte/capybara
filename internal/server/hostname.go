package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"capybara/internal/openwrt"
)

func (a *api) hostname(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		state, err := a.router.Hostname(ctx)
		if err != nil {
			hostnameFailure(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state)
		return
	}

	// 快照里的空字符串代表尚未配置持久名称, 三个字段均须显式提供字符串.
	var name, live, configured *string
	if !readObject(w, r, 4096, map[string]any{
		"hostname": &name, "expectedHostname": &live, "expectedConfigured": &configured,
	}) {
		return
	}
	if name == nil || live == nil || configured == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	expected := openwrt.HostnameState{Hostname: *live, Configured: *configured}
	if !expected.Valid() || !openwrt.ValidHostname(*name) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	if err := a.router.SetHostname(ctx, expected, *name); err != nil {
		hostnameFailure(w, err)
		return
	}
	// 写锁释放后仍可能出现外部修改. 只有最新会话的设备名与目标一致时才确认保存.
	info, err := a.router.Status(ctx)
	if err != nil || info.Hostname == "" {
		w.WriteHeader(http.StatusConflict)
		return
	}
	if info.Hostname != *name {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	a.respond(w, r, info)
}

func hostnameFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, openwrt.ErrInvalidHostname):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, openwrt.ErrHostnameChanged):
		w.WriteHeader(http.StatusPreconditionFailed)
	case errors.Is(err, openwrt.ErrHostnamePending):
		w.WriteHeader(http.StatusLocked)
	case errors.Is(err, openwrt.ErrHostnameUnconfirmed):
		w.WriteHeader(http.StatusConflict)
	default:
		failure(w, err)
	}
}
