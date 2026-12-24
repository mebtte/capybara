package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsrules/platform"
	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

const dnsPath = sessionPath + "/dns-rules"

func dnsError(w http.ResponseWriter, err error) {
	status := 400
	msg := err.Error()
	switch {
	case errors.Is(err, dnsconfig.ErrBusy), errors.Is(err, openwrt.ErrHostsPending):
		status = 423
		msg = "正在修改域名规则或有待应用的 DHCP 更改, 请稍后重试"
	case errors.Is(err, dnsconfig.ErrChanged), errors.Is(err, openwrt.ErrHostsChanged):
		status = 412
		msg = dnsconfig.ErrChanged.Error()
	case errors.Is(err, dnsconfig.ErrConflict), errors.Is(err, openwrt.ErrHostConflict), errors.Is(err, openwrt.ErrCronConflict):
		status = 409
		msg = dnsconfig.ErrConflict.Error()
	case errors.Is(err, platform.ErrConflict):
		status = 409
		msg = platform.ErrConflict.Error()
	case errors.Is(err, dnsconfig.ErrStorage):
		status = 503
		msg = dnsconfig.ErrStorage.Error()
	case errors.Is(err, dnsconfig.ErrApply):
		status = 503
		msg = dnsconfig.ErrApply.Error()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, map[string]string{"error": msg})
}

func (a *api) dnsLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	q := r.URL.Query()
	r2 := r.Clone(r.Context())
	r2.URL.RawQuery = ""
	if !a.authorizeUpdate(w, r2) {
		return
	}
	if len(q) != 1 || len(q["name"]) != 1 {
		w.WriteHeader(400)
		return
	}
	if a.dns == nil {
		dnsError(w, dnsconfig.ErrStorage)
		return
	}
	rule, source, err := a.dns.Explain(r.Context(), q.Get("name"))
	if err != nil {
		dnsError(w, err)
		return
	}
	writeJSON(w, map[string]string{"action": rule.Action, "source": source, "name": rule.Name, "ipv4": rule.IPv4, "ipv6": rule.IPv6})
}

func (a *api) dnsRequest(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeUpdate(w, r) {
		return
	}
	if a.dns == nil {
		dnsError(w, dnsconfig.ErrStorage)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodPost {
		cmd, ok := readDNSCommand(w, r)
		if !ok {
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(75 * time.Second))
		finish := a.beginActivity(w, sharedChange)
		if finish == nil {
			dnsError(w, dnsconfig.ErrBusy)
			return
		}
		defer finish()
		var err error
		switch cmd.Action {
		case "rules":
			err = a.dns.SetRules(ctx, cmd.Revision, cmd.Rules)
			if err == nil {
				a.syncAfterSave(ctx, true)
			}
		case "reorder":
			err = a.dns.Reorder(ctx, cmd.Revision, cmd.Preset, cmd.IDs)
			if err == nil && !cmd.Preset {
				a.syncResource(ctx, webdav.Subscriptions)
			}
		case "save", "delete":
			err = a.dns.Edit(ctx, cmd.Revision, cmd.Subscription, cmd.Action == "delete")
			if err == nil {
				if !cmd.Subscription.Preset {
					a.syncResource(ctx, webdav.Subscriptions)
				}
				a.startPendingDNS(ctx)
			}
		case "update":
			err = a.startDNS(ctx, cmd.Revision, cmd.ID)
		}
		// 保存也会处理旧的恢复记录, 由调度器重新确认被暂停的任务.
		if a.dnsBlocked.Load() || err != nil && a.dns.Pending() {
			a.scheduleRecovery(recoverDNS)
		}
		if err != nil {
			dnsError(w, err)
			return
		}
	}
	state, err := a.dns.State(ctx)
	if err != nil {
		dnsError(w, err)
		return
	}
	a.dnsTask.Lock()
	if a.dnsTask.active {
		state.Running = true
		for i, s := range state.Subscriptions {
			state.Subscriptions[i].Updating = s.Enabled && (s.ID == a.dnsTask.id || a.dnsTask.id == "" && (s.Pending || a.dnsTask.all))
		}
	}
	if state.Error == "" {
		state.Error = a.dnsTask.message
	}
	a.dnsTask.Unlock()
	writeJSON(w, state)
}

func (a *api) recoverDNS(ctx context.Context) bool {
	if a.dns == nil {
		return false
	}
	var err error
	if _, native := a.router.(*openwrt.Client); native {
		// 停用的规则服务也可能留有旧启动脚本和固件保留清单.
		err = platform.Migrate("/")
	}
	if err == nil {
		err = a.dns.Recover(ctx)
	}
	blocked := errors.Is(err, dnsconfig.ErrConflict) || errors.Is(err, openwrt.ErrCronConflict) || errors.Is(err, platform.ErrConflict)
	a.dnsBlocked.Store(blocked)
	return err != nil && !blocked
}
