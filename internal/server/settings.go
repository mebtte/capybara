package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"syscall"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type Runtime struct {
	SampleTraffic         func(context.Context)
	Tasks                 taskManager
	ScheduleTraffic       func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error)
	ScheduleStatusHistory func(context.Context) error
	Temperatures          func(context.Context) []store.Temperature
	RetryWiFi             func(context.Context) bool
	WiFiRecoveryStatus    func() openwrt.WiFiRecovery
	UpgradeRebootGuard    func(context.Context) error
	FinishUpdate          func() error
	Port                  func() int
	ChangePort            func(ctx context.Context, port int, save func(context.Context) error) error
	Version               string
	Updater               Updater
	Firmware              FirmwareUpdater
	UpdateFailure         string
	// MigrateInstallation 在完成升级清理后独占运行, 可由系统恢复任务重新调用.
	MigrateInstallation func(context.Context) error
}

type serviceSettings struct {
	Port  int  `json:"port"`
	Fixed bool `json:"fixed"`
}

func (a *api) settings(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	fixed := a.runtime.ChangePort == nil
	if r.Method == http.MethodGet {
		writeJSON(w, serviceSettings{a.runtime.Port(), fixed})
		return
	}
	var port, expected int
	if !readObject(w, r, 128, map[string]any{"port": &port, "expectedPort": &expected}) {
		return
	}
	if !store.ValidPort(port) || expected < 1 || expected > 65535 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if fixed {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	// 端口切换会更新管理防火墙, 与 WiFi 编辑和服务重启互斥.
	finish := a.beginActivity(w, exclusiveChange)
	if finish == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer finish()
	// 在管理端口和防火墙共用的独占锁内核对. 已经切换成功的重试直接确认.
	current := a.runtime.Port()
	if port == current {
		writeJSON(w, serviceSettings{current, false})
		return
	}
	if expected != current {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(100 * time.Second))
	save := func(ctx context.Context) error { return a.db.SetPort(ctx, port) }
	err := a.runtime.ChangePort(r.Context(), port, save)
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		w.WriteHeader(http.StatusConflict)
	case err != nil:
		failure(w, err)
	default:
		w.Header().Set("Connection", "close")
		w.Header().Set("X-Capybara-Port", strconv.Itoa(port))
		writeJSON(w, serviceSettings{port, false})
	}
}
