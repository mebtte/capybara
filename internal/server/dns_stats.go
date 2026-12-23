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
	period := "24h"
	if len(q) > 0 {
		period = q.Get("range")
	}
	window, ok := dnsstats.Period(period)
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
	revision, enabled, err = a.dns.Enhanced(ctx, revision, enabled)
	if err != nil {
		dnsError(w, err)
		return
	}
	now := time.Now()
	if period == "30d" {
		if local, _, err := tasks.RouterTime(ctx); err == nil {
			now = local
		}
	}
	writeJSON(w, a.dnsStats.Report(ctx, a.db, now, window, revision, enabled))
}
