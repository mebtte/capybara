package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

type setupStatus struct {
	RequestID string `json:"requestId,omitempty"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
}

type trafficTask struct {
	mu       sync.Mutex
	status   setupStatus
	archive  archiveMonitor
	done     chan struct{}
	stopping bool
}

func (a *api) trafficSetup(w http.ResponseWriter, r *http.Request) {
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
	// GET 默认属于安全方法, 查询安装进度也核对浏览器提供的来源.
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
	repair := r.URL.Path == archivePath
	var expected string
	if r.Method == http.MethodPost {
		var ok bool
		expected, ok = readField(w, r, "expected", 128)
		if !ok {
			return
		}
		valid := openwrt.ValidTrafficSetupExpectation
		if repair {
			valid = openwrt.ValidRevision
		}
		if !valid(expected) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	} else if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0)); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	status, ok := a.taskStatus(w, r.Context(), expected, repair)
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		w.WriteHeader(http.StatusAccepted)
	}
	_ = json.NewEncoder(w).Encode(status)
}

// 安装和归档修复共享写入名额, 各自保留任务结果. 同类请求复用正在执行的任务.
func (a *api) taskStatus(w http.ResponseWriter, ctx context.Context, expected string, repair bool) (setupStatus, bool) {
	start := expected != ""
	job := &a.setup
	job.mu.Lock()
	defer job.mu.Unlock()
	status := &job.status
	if repair {
		status = &job.archive.status
	}
	if start && (job.stopping || job.done != nil && status.State != "running") {
		return setupStatus{}, false
	}
	if start && job.done == nil {
		if repair && (job.archive.issue == nil || job.archive.issue.Revision != expected) {
			return setupStatus{State: "changed"}, true
		}
		mode := packageChange
		if repair {
			mode = sharedChange
		}
		finish := a.beginActivity(w, mode)
		if finish == nil {
			return setupStatus{}, false
		}
		job.archive.cancelProbe()
		*status = setupStatus{State: "running"}
		job.done = make(chan struct{})
		if repair {
			diagnostics.Info(ctx, "traffic.repair", "started")
			go a.repairArchive(context.WithoutCancel(ctx), *job.archive.issue, finish)
		} else {
			diagnostics.Info(ctx, "traffic.setup", "started")
			go a.runTrafficSetup(context.WithoutCancel(ctx), expected, finish)
		}
	}
	if status.State == "" {
		return setupStatus{State: "idle"}, true
	}
	return *status, true
}

func (a *api) runTrafficSetup(parent context.Context, expected string, finish func()) {
	start := time.Now()
	// 浏览器关闭页面后继续完成安装, 独立限定操作时长.
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	err := a.router.SetupTraffic(ctx, expected)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	result := setupStatus{State: "success"}
	if errors.Is(err, openwrt.ErrTrafficSetupChanged) {
		// 轮询端收到 changed 后重新读取服务状态, 等待用户选择当前操作.
		result.State = "changed"
		a.traffic.Invalidate()
		diagnostics.Warn(ctx, "traffic.setup", "skipped", diagnostics.Reason("conflict"), diagnostics.Elapsed(start))
	} else if err != nil {
		result = setupStatus{State: "failed", Reason: setupReason(err), RequestID: diagnostics.RequestID(ctx)}
		diagnostics.Error(ctx, "traffic.setup", "failed", diagnostics.Reason(result.Reason), diagnostics.Elapsed(start))
	} else {
		// 计数服务已可用. 归档检查沿用安装时限, 超时后由后台独立重试.
		a.scheduleTraffic(ctx)
		diagnostics.Info(ctx, "traffic.setup", "success", diagnostics.Elapsed(start))
		a.traffic.Invalidate()
	}
	a.setup.complete(&a.setup.status, result, finish)
}

func (job *trafficTask) complete(status *setupStatus, result setupStatus, finish func()) {
	job.mu.Lock()
	// 先释放安装占用, 再向轮询者发布完成状态.
	if finish != nil {
		finish()
	}
	*status = result
	close(job.done)
	job.done = nil
	job.mu.Unlock()
}

func setupReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, openwrt.ErrPackageInstall), errors.Is(err, openwrt.ErrNLBWMissing):
		return "install"
	case errors.Is(err, openwrt.ErrTrafficConfig), errors.Is(err, openwrt.ErrNLBWMismatch):
		return "config"
	case errors.Is(err, openwrt.ErrTrafficStart), errors.Is(err, openwrt.ErrNLBWStopped):
		return "start"
	default:
		return "unknown"
	}
}

// WaitForSetup 在 HTTP 停止接收请求后关闭后台任务, 再移交更新保护锁.
func (a *api) WaitForSetup() {
	job := &a.setup
	job.mu.Lock()
	job.stopping = true
	job.archive.cancelProbe()
	probe := job.archive.probe
	done := job.done
	job.mu.Unlock()
	a.davTasks.stop()
	a.dnsTask.stop()
	a.proxyTask.stop()
	a.dohTask.stop()
	a.recovery.stop()
	a.traffic.Stop()
	a.updates.stop()
	a.firmware.stop(a.runtime.Firmware)
	if probe != nil {
		<-probe
	}
	if done != nil {
		<-done
	}
}
