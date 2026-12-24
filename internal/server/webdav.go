package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/rulesync"
	"capybara/internal/webdav"
)

const (
	webdavPath      = sessionPath + "/webdav"
	rulesSyncPath   = proxyPath + "/rules-sync"
	outletsSyncPath = proxyPath + "/outlets-sync"
	feedSyncPath    = sessionPath + "/dns-subscriptions/sync"
	hostsSyncPath   = sessionPath + "/hosts/sync"
)

func davError(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	message := err.Error()
	switch {
	case errors.Is(err, rulesync.ErrChanged), errors.Is(err, openwrt.ErrRuleSyncChanged):
		code, message = 412, rulesync.ErrChanged.Error()
	case errors.Is(err, rulesync.ErrBusy):
		code = 423
	case errors.Is(err, openwrt.ErrRuleSyncPending), errors.Is(err, openwrt.ErrCronConflict):
		code, message = 409, "请核对 WebDAV 的同步计划和系统恢复状态"
	case errors.Is(err, openwrt.ErrCronMissing), errors.Is(err, openwrt.ErrCronStopped):
		code, message = 503, "请检查 cron 服务和卡皮巴拉安装情况"
	case errors.Is(err, rulesync.ErrStorage):
		code = 503
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func (a *api) authorizeDAV(w http.ResponseWriter, r *http.Request) bool {
	if !a.authorizeUpdate(w, r) {
		return false
	}
	if a.dav == nil {
		davError(w, rulesync.ErrStorage)
		return false
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Second))
	return true
}

func (a *api) webdavSettings(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeDAV(w, r) {
		return
	}
	var result rulesync.Settings
	var err error
	if r.Method == http.MethodGet {
		result, err = a.dav.Settings()
	} else {
		var action, revision string
		var cfg webdav.Config
		var address, username, password *string
		if !readObject(w, r, 32<<10, map[string]any{
			"action": &action, "revision": &revision, "address": &address,
			"username": &username, "password": &password,
		}) {
			return
		}
		if address == nil || username == nil || password == nil || !openwrt.ValidRevision(revision) {
			davError(w, rulesync.ErrInvalid)
			return
		}
		cfg = webdav.Config{Address: *address, Username: *username, Password: *password}
		finish := a.beginActivity(w, sharedChange)
		if finish == nil {
			davError(w, rulesync.ErrBusy)
			return
		}
		defer finish()
		result, err = a.dav.Configure(r.Context(), action, revision, cfg)
		if err == nil && action == "save" && result.Revision != revision {
			a.syncAfterSave(r.Context(), false)
			a.syncResource(r.Context(), webdav.ProxyOutlets)
			a.syncAfterSave(r.Context(), true)
			a.syncResource(r.Context(), webdav.Subscriptions)
			a.syncResource(r.Context(), webdav.Tasks)
		}
	}
	if err != nil {
		davError(w, err)
		return
	}
	writeJSON(w, result)
}

type syncPlan openwrt.SyncPlan

// 时间和星期只使用结构化字段, 拒绝重复键和遗漏的周日值.
func (p *syncPlan) UnmarshalJSON(data []byte) error {
	var day *int
	dec := json.NewDecoder(bytes.NewReader(data))
	if !decodeFields(dec, map[string]any{"kind": &p.Kind, "time": &p.Time, "day": &day}) || day == nil {
		return rulesync.ErrPlan
	}
	p.Day = *day
	return nil
}

type syncChoices map[string]string

// 每个冲突只允许一次选择, 重复 ID 或缺少选项时要求重新核对.
func (choices *syncChoices) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return rulesync.ErrInvalid
	}
	*choices = syncChoices{}
	for d.More() {
		k, err := d.Token()
		id, ok := k.(string)
		var v string
		if err != nil || !ok || !openwrt.ValidRevision(id) || (*choices)[id] != "" || d.Decode(&v) != nil || v != "local" && v != "remote" {
			return rulesync.ErrInvalid
		}
		(*choices)[id] = v
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return rulesync.ErrInvalid
	}
	return nil
}

func (a *api) syncRequest(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeDAV(w, r) {
		return
	}
	resource := webdav.ProxyRules
	switch r.URL.Path {
	case outletsSyncPath:
		resource = webdav.ProxyOutlets
	case taskBackupPath:
		resource = webdav.Tasks
	case hostsSyncPath:
		resource = webdav.Hosts
	case feedSyncPath:
		resource = webdav.Subscriptions
	}
	j := a.dav.Job(resource)
	if r.Method == http.MethodPost {
		var cmd rulesync.Command
		var choices syncChoices
		var plan *syncPlan
		fields := map[string]any{"action": &cmd.Action, "revision": &cmd.Revision, "plan": &optionalField{&plan}}
		if resource != webdav.Tasks {
			fields["choices"] = &choices
		}
		if !readObject(w, r, 64<<10, fields) {
			return
		}
		if !openwrt.ValidRevision(cmd.Revision) {
			davError(w, rulesync.ErrInvalid)
			return
		}
		cmd.Choices = choices
		cmd.Plan = (*openwrt.SyncPlan)(plan)
		if err := a.startSync(w, r, resource, cmd); err != nil {
			davError(w, err)
			return
		}
	}
	status, err := j.Status(r.Context())
	if err != nil {
		davError(w, rulesync.ErrStorage)
		return
	}
	status.Running = status.Running || a.davTasks.running(resource)
	writeJSON(w, status)
}
