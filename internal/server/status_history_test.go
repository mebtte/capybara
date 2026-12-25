package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"capybara/internal/store"
)

func TestStatusHistoryAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openDatabase(t, path)
	now := time.Now().Add(-time.Minute)
	used := 0.0
	if err := store.RecordStatusSample(t.Context(), path, store.StatusCounters{Time: now.Unix()},
		store.StatusPoint{Memory: &used}); err != nil {
		t.Fatal(err)
	}
	h := NewWithRuntime(&fakeRouter{}, fstest.MapFS{}, db, Runtime{
		Temperatures: func(context.Context) []store.Temperature {
			return []store.Temperature{{ID: "soc", Name: "SoC", Celsius: 52.25}}
		},
	})
	const endpoint = "/api/session/status-history"
	login := request(h, http.MethodPost, valid, nil, "http://example.com")
	if login.Code != http.StatusOK || len(login.Result().Cookies()) == 0 {
		t.Fatal(login.Code)
	}
	cookie := login.Result().Cookies()[0]
	read := func(target string, session *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if session != nil {
			req.AddCookie(session)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: %d want %d", target, w.Code, status)
		}
		return w
	}
	read(endpoint, nil, http.StatusUnauthorized)
	read(endpoint+"?other=0", cookie, http.StatusBadRequest)
	read(endpoint+"?after=-1", cookie, http.StatusBadRequest)
	w := read(endpoint, cookie, http.StatusOK)
	var report struct {
		Points       []store.StatusPoint
		Temperatures []store.Temperature
	}
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || len(report.Points) != 1 ||
		report.Points[0].Memory == nil || *report.Points[0].Memory != 0 ||
		len(report.Temperatures) != 1 || report.Temperatures[0].Celsius != 52.25 {
		t.Fatal(w.Body.String(), err)
	}
}
