package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/proxy"
	"capybara/internal/update"
)

// 发布元数据只在服务端保留. 浏览器确认的版本必须与本次检查和下载一致.
type Updater interface {
	Supported() bool
	Latest(context.Context) (update.Release, error)
	Download(context.Context, update.Release, func(int64)) error
	Restart(context.Context, update.Release) error
}

type updateStatus struct {
	Current    string             `json:"current"`
	Supported  bool               `json:"supported"`
	State      string             `json:"state"`
	Latest     string             `json:"latest,omitempty"`
	Size       int64              `json:"size,omitempty"`
	Downloaded int64              `json:"downloaded,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	Space      *update.SpaceError `json:"space,omitempty"`
	RequestID  string             `json:"requestId,omitempty"`
}

type updateTask struct {
	finishActivity func()
	mu             sync.Mutex
	status         updateStatus
	release        update.Release
	done           chan struct{}
	cancel         context.CancelFunc
	stopping       bool
}

func (u *updateTask) init(rt Runtime) {
	u.status = updateStatus{Current: rt.Version, State: "idle"}
	if rt.UpdateFailure != "" {
		u.status.State, u.status.Reason = "failed", rt.UpdateFailure
	}
}

func (a *api) serviceUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeUpdate(w, r) {
		return
	}
	job := &a.updates
	if r.Method == http.MethodGet {
		job.mu.Lock()
		status := job.status
		job.mu.Unlock()
		// 候选程序启动时仍使用临时路径, 就绪并原子替换之后再核对安装位置.
		status.Supported = update.IsRelease(status.Current) && a.runtime.Updater != nil && a.runtime.Updater.Supported()
		writeJSON(w, status)
		return
	}
	var action string
	var version, target *string
	fields := map[string]any{
		"action": &action, "version": &optionalField{target: &version}, "target": &optionalField{target: &target},
	}
	if !readObject(w, r, 256, fields) {
		return
	}
	var expected string
	if target != nil {
		if action == "restart" || *target != "" && !proxy.ValidOutletID(*target) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		expected = *target
	}
	switch action {
	case "check":
		if version != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	case "download", "restart":
		if version == nil || *version == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	setAction(w, "service."+action)
	status, code := a.startUpdate(w, r.Context(), action, version, expected)
	if code != http.StatusAccepted {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(status)
}

func (a *api) startUpdate(w http.ResponseWriter, ctx context.Context, action string, version *string, target string) (updateStatus, int) {
	u := &a.updates
	u.mu.Lock()
	defer u.mu.Unlock()
	// 检查版本也会清理候选程序, 所有更新操作都先核对服务端的构建标签.
	if !update.IsRelease(u.status.Current) {
		return updateStatus{}, http.StatusUnprocessableEntity
	}
	if u.stopping || u.done != nil || u.status.State == "restarting" || a.runtime.Updater == nil {
		return updateStatus{}, http.StatusServiceUnavailable
	}
	u.status.Supported = a.runtime.Updater.Supported()
	if action != "check" {
		if !u.status.Supported {
			return updateStatus{}, http.StatusUnprocessableEntity
		}
		if *version != u.release.Version || u.release.CheckUpgrade(u.status.Current) != nil ||
			(action == "download" && u.status.State != "available") ||
			(action == "restart" && u.status.State != "ready") {
			return updateStatus{}, http.StatusConflict
		}
	}
	// 重启期间保留当前进度, 允许查询.
	mode := sharedChange
	if action == "restart" {
		mode = exclusiveChange
	} else {
		// 浏览器仅提交看到的出口 ID. 接受任务前核对最新设置, 由服务端生成本机连接参数.
		endpoint, err := a.proxy.ProgramUpdateProxy(ctx, target)
		switch {
		case errors.Is(err, proxy.ErrChanged):
			return updateStatus{}, http.StatusConflict
		case errors.Is(err, proxy.ErrBusy):
			return updateStatus{}, http.StatusServiceUnavailable
		case err != nil || (endpoint == nil) != (target == ""):
			return updateStatus{}, http.StatusFailedDependency
		}
		if endpoint != nil {
			ctx = update.WithProxy(ctx, endpoint)
		}
	}
	if u.finishActivity = a.beginActivity(w, mode); u.finishActivity == nil {
		return updateStatus{}, http.StatusServiceUnavailable
	}
	switch action {
	case "check":
		u.status = updateStatus{Current: u.status.Current, Supported: u.status.Supported, State: "checking"}
		u.release = update.Release{}
	case "download":
		u.status.State = "downloading"
	case "restart":
		u.status.State = "restarting"
	}
	u.done = make(chan struct{})
	ctx, u.cancel = context.WithCancel(context.WithoutCancel(ctx))
	diagnostics.Info(ctx, "service."+action, "started")
	go a.runUpdate(ctx, action, u.release, target != "")
	return u.status, http.StatusAccepted
}

func (a *api) runUpdate(ctx context.Context, action string, release update.Release, proxied bool) {
	u, updater := &a.updates, a.runtime.Updater
	start := time.Now()
	var err error
	switch action {
	case "check":
		release, err = updater.Latest(ctx)
	case "download":
		err = updater.Download(ctx, release, func(n int64) {
			u.mu.Lock()
			u.status.Downloaded = n
			u.mu.Unlock()
		})
	case "restart":
		err = updater.Restart(ctx, release)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	// 切换已确认时保留保护直至服务交接. 下载完成或任务失败后可立即重试.
	if action != "restart" || err != nil {
		u.releaseActivity()
	}
	// 仅对更高版本核对兼容名单. 本机已是最新版时仍可读取早期发布的元数据.
	newer := action == "check" && err == nil && update.Newer(release.Version, u.status.Current)
	if newer {
		err = release.CheckUpgrade(u.status.Current)
	}
	if err != nil {
		u.status.State, u.status.RequestID = "failed", diagnostics.RequestID(ctx)
		u.status.Reason, u.status.Space = updateFailure(err)
		if proxied && (u.status.Reason == "network" || u.status.Reason == "timeout") {
			u.status.Reason = "proxy"
		}
		reason := u.status.Reason
		if reason == "incompatible" {
			u.status.Latest = release.Version
			reason = "update_incompatible"
		}
		diagnostics.Error(ctx, "service."+action, "failed", diagnostics.Reason(reason), diagnostics.Elapsed(start))
	} else if action != "restart" {
		u.release, u.status.Latest, u.status.Size = release, release.Version, release.Size
		u.status.State = "latest"
		if action == "download" {
			u.status.State = "ready"
		} else if newer {
			u.status.State = "available"
		}
		diagnostics.Info(ctx, "service."+action, "success", diagnostics.Elapsed(start))
	}
	u.cancel()
	close(u.done)
	u.done = nil
}

func (u *updateTask) releaseActivity() {
	if u.finishActivity != nil {
		u.finishActivity()
		u.finishActivity = nil
	}
}

func (u *updateTask) stop() {
	u.mu.Lock()
	u.stopping = true
	done := u.done
	if done != nil {
		u.cancel()
	}
	u.mu.Unlock()
	if done != nil {
		<-done
	}
	u.mu.Lock()
	u.releaseActivity()
	u.mu.Unlock()
}

func updateFailure(err error) (string, *update.SpaceError) {
	var space *update.SpaceError
	switch {
	case errors.Is(err, update.ErrCleanupConflict):
		return "conflict", nil
	case errors.As(err, &space):
		// 只向登录用户提供固定分区标识和检查时的容量快照. 容量异常时沿用通用存储错误.
		if space != nil && space.AvailableBytes >= 0 && space.RequiredBytes > space.AvailableBytes {
			switch space.Target {
			case "shared", "program", "database":
				snapshot := *space
				return "space", &snapshot
			}
		}
		return "storage", nil
	case errors.Is(err, update.ErrNoRelease):
		return "no_release", nil
	case errors.Is(err, update.ErrRateLimit):
		return "rate_limit", nil
	case errors.Is(err, update.ErrInvalidRelease):
		return "release", nil
	case errors.Is(err, update.ErrIncompatible):
		return "incompatible", nil
	case errors.Is(err, update.ErrVerification):
		return "verification", nil
	case errors.Is(err, update.ErrStorage):
		return "storage", nil
	case errors.Is(err, update.ErrNetwork):
		return "network", nil
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", nil
	default:
		return "install", nil
	}
}
