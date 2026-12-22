package server

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"

	"capybara/internal/openwrt"
)

func (a *api) systemRecovery(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !allowWrite(w, r) {
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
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
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodGet {
		if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0)); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeJSON(w, a.recoveryStatus())
		return
	}
	var id, expected string
	if !readObject(w, r, 256, map[string]any{"id": &id, "expected": &expected}) {
		return
	}
	index := slices.Index(recoveryNames[:], id)
	if index < 0 || !openwrt.ValidRevision(expected) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	kind := recoveryKind(index)
	finish := a.beginActivity(w, kind.mode())
	if finish == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	// 只允许提前执行已存在的恢复任务. 版本过期或自动恢复已经完成时, 请页面重新核对.
	current := a.recoveryStatus()
	idx := slices.IndexFunc(current.Tasks, func(task recoveryTask) bool { return task.ID == id })
	q := &a.recovery
	q.mu.Lock()
	switch {
	case q.stopping || q.jobs[kind].cancel != nil:
		q.mu.Unlock()
		finish()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	case current.Revision != expected || q.version != current.version || idx < 0:
		q.mu.Unlock()
		finish()
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	q.jobs[kind].delay = 0
	a.startRecoveryLocked(r.Context(), kind, finish)
	current.Tasks[idx] = recoveryTask{ID: id, State: "running"}
	current.Revision = openwrt.Revision([]any{q.version, current.Tasks})
	q.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(current)
}
