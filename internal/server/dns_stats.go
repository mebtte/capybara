package server

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"capybara/internal/dnsconfig"
	"capybara/internal/dnsstats"
	"capybara/internal/openwrt"
	"capybara/internal/tasks"
)

const dnsStatsPath = sessionPath + "/dns-stats"

func (a *api) dnsStatsRequest(w http.ResponseWriter, r *http.Request) {
	req := r.Clone(r.Context())
	req.URL.RawQuery = ""
	if !a.authorizeUpdate(w, req) {
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	period := "7d"
	if len(q) > 0 {
		period = q.Get("range")
	}
	days, ok := dnsstats.Period(period)
	if err != nil || !ok || len(q) > 1 || len(q["range"]) > 1 {
		w.WriteHeader(400)
		return
	}
	if a.dns == nil || a.dnsStats.Rules == nil || a.db == nil {
		dnsError(w, dnsconfig.ErrStorage)
		return
	}
	var revision string
	var enabled bool
	if r.Method == http.MethodPost {
		if !readObject(w, r, 512, map[string]any{"revision": &dnsField{&revision}, "enhanced": &dnsField{&enabled}}) {
			return
		}
		if !openwrt.ValidRevision(revision) {
			w.WriteHeader(400)
			return
		}
		finish := a.beginActivity(w, sharedChange)
		if finish == nil {
			dnsError(w, dnsconfig.ErrBusy)
			return
		}
		defer finish()
	}
	ctx, stop := context.WithTimeout(r.Context(), 7*time.Second)
	defer stop()
	// 优先使用含夏令时规则的路由器时区. 旧固件回退到流量统计使用的本地时钟.
	now, _, err := tasks.RouterTime(ctx)
	if err != nil {
		now, err = a.router.LocalTime(ctx)
		if err != nil {
			dnsError(w, dnsconfig.ErrStorage)
			return
		}
	}
	revision, enabled, err = a.dns.Enhanced(ctx, revision, enabled)
	if err != nil {
		dnsError(w, err)
		return
	}
	writeJSON(w, a.dnsStats.Report(ctx, a.db, now, days, revision, enabled))
}
