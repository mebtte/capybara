package server

import (
	"errors"
	"net/http"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

// 只读取指定设备的重置基准. 实时流量持续变化或 nlbwmon 样本损坏时也可打开确认弹窗.
func (a *api) resetRevision(w http.ResponseWriter, r *http.Request, mac string) string {
	baseline, err := a.traffic.Resets.TrafficReset(r.Context(), mac)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return ""
	}
	return openwrt.Revision([]any{mac, baseline})
}

func (a *api) trafficReset(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if !sameOrigin(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !a.authorized(w, r, sessionID(r)) {
			return
		}
		query := r.URL.Query()
		mac := openwrt.DeviceMAC(query.Get("mac"))
		if mac == "" || len(query) != 1 || len(query["mac"]) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if version := a.resetRevision(w, r, mac); version != "" {
			writeJSON(w, map[string]string{"revision": version})
		}
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !allowWrite(w, r) {
		return
	}
	// 每次重置需显式确认, 目标设备由 JSON 中唯一的 MAC 指定.
	confirm := r.Header.Values("X-Capybara-Confirm")
	if !sameOrigin(r) || len(confirm) != 1 || confirm[0] != "reset-device-traffic" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var raw, revision string
	if !readObject(w, r, 256, map[string]any{"mac": &raw, "revision": &revision}) {
		return
	}
	mac := openwrt.DeviceMAC(raw)
	if mac == "" || !openwrt.ValidRevision(revision) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// 从实时采样到持久化基准共用独占锁, 与并发重置、安装服务和服务升级互斥.
	finish := a.beginActivity(w, exclusiveChange)
	if finish == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer finish()
	// 用户重置和待重置恢复共用独占锁. 在采样和持久化前拦住已经过期的确认.
	current := a.resetRevision(w, r, mac)
	if current == "" {
		return
	}
	if current != revision {
		// 同一接口的普通 412 已用于提示 nlbwmon 配置不匹配.
		w.Header().Set("X-Capybara-Reset-Changed", "1")
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	if handled, err := a.traffic.ResetMeter(r.Context(), a.router, a.db, mac); err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	} else if handled {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	pending, err := a.traffic.Reset(r.Context(), a.router, mac)
	if err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	}
	if pending {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func trafficErrorStatus(err error) int {
	switch {
	case errors.Is(err, openwrt.ErrNLBWMismatch):
		return http.StatusPreconditionFailed
	case errors.Is(err, traffic.ErrResetCheckpoint):
		return http.StatusInsufficientStorage
	case errors.Is(err, traffic.ErrResetStorage):
		return http.StatusInternalServerError
	case errors.Is(err, traffic.ErrNotDaily):
		return http.StatusConflict
	case errors.Is(err, openwrt.ErrNLBWMissing):
		return http.StatusFailedDependency
	case errors.Is(err, openwrt.ErrNLBWStopped):
		return http.StatusBadGateway
	default:
		return http.StatusServiceUnavailable
	}
}
