package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"capybara/internal/doh"
)

const dohPath = sessionPath + "/doh"

type dohRouter interface {
	DoH(context.Context) (doh.Status, error)
	ApplyDoH(context.Context, doh.Command) error
	TestDoH(context.Context, doh.TestRequest) ([]doh.Result, error)
	RecoverDoH(context.Context) error
}

func (a *api) dohStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorizeUpdate(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	state, err := a.router.DoH(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	writeJSON(w, state)
}

func (a *api) dohSetup(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeUpdate(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, a.dohTask.current())
		return
	}
	var cmd doh.Command
	if !readObject(w, r, dohInputLimit, map[string]any{
		"action": &cmd.Action, "revision": &cmd.Revision, "config": (*dohConfig)(&cmd.Config),
	}) {
		return
	}
	if !cmd.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !a.startDoH(w, r.Context(), cmd) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(setupStatus{State: "running"})
}

func (a *api) dohTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorizeUpdate(w, r) {
		return
	}
	var req doh.TestRequest
	if !readObject(w, r, dohInputLimit, map[string]any{
		"providers": (*dohProviders)(&req.Providers), "domain": &optionalField{(*wifiText)(&req.Domain)},
	}) {
		return
	}
	if !req.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// 服务商测试可使用尚未保存的设置, 同时只允许一组并发探测.
	if !a.testingDoH.CompareAndSwap(false, true) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer a.testingDoH.Store(false)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	results, err := a.router.TestDoH(ctx, req)
	switch {
	case errors.Is(err, doh.ErrInvalid):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, context.DeadlineExceeded):
		w.WriteHeader(http.StatusGatewayTimeout)
	case err != nil:
		failure(w, err)
	default:
		writeJSON(w, map[string][]doh.Result{"results": results})
	}
}
