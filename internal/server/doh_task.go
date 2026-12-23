package server

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/doh"
	"capybara/internal/openwrt"
)

type dohTask struct {
	mu       sync.Mutex
	status   setupStatus
	command  string
	done     chan struct{}
	stopping bool
}

func (t *dohTask) current() setupStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status.State == "" {
		return setupStatus{State: "idle"}
	}
	return t.status
}

func (t *dohTask) stop() {
	t.mu.Lock()
	t.stopping = true
	done := t.done
	t.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (a *api) startDoH(w http.ResponseWriter, ctx context.Context, cmd doh.Command) bool {
	t := &a.dohTask
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopping {
		return false
	}
	// 重复提交同一操作沿用进度. 另一个编辑器提交的不同目标需等当前操作完成后再核对版本.
	key := openwrt.Revision(cmd)
	if t.done != nil {
		return t.command == key
	}
	mode := sharedChange
	if cmd.Action == "install" {
		mode = packageChange
	}
	finish := a.beginActivity(w, mode)
	if finish == nil {
		return false
	}
	t.command, t.done = key, make(chan struct{})
	t.status = setupStatus{State: "running"}
	diagnostics.Info(ctx, "dns.setup", "started")
	go a.runDoH(context.WithoutCancel(ctx), cmd, finish)
	return true
}

func (a *api) runDoH(parent context.Context, cmd doh.Command, finish func()) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	err := a.router.ApplyDoH(ctx, cmd)
	if err != nil && ctx.Err() != nil {
		err = errors.Join(err, ctx.Err())
	}
	if errors.Is(err, doh.ErrRecovery) || a.dohBlocked.Load() {
		a.scheduleRecovery(recoverDoH)
	}
	status := setupStatus{State: "success"}
	switch {
	case errors.Is(err, doh.ErrChanged) && !errors.Is(err, doh.ErrRecovery):
		status.State = "changed"
		diagnostics.Warn(ctx, "dns.setup", "skipped", diagnostics.Reason("conflict"), diagnostics.Elapsed(start))
	case err != nil:
		reason, logReason := dohFailure(err)
		status = setupStatus{State: "failed", Reason: reason, RequestID: diagnostics.RequestID(ctx)}
		diagnostics.Error(ctx, "dns.setup", "failed", diagnostics.Reason(logReason), diagnostics.Elapsed(start))
	default:
		diagnostics.Info(ctx, "dns.setup", "success", diagnostics.Elapsed(start))
	}
	// 轮询端看见完成状态后即可重试或触发其他安装.
	t := &a.dohTask
	t.mu.Lock()
	finish()
	t.status = status
	close(t.done)
	t.done = nil
	t.mu.Unlock()
}

// 只公开固定原因. 软件包输出和 DoH 服务商地址保留在调用边界内.
func dohFailure(err error) (reason, logReason string) {
	switch {
	case errors.Is(err, doh.ErrRecovery):
		return "recovery", "rollback"
	case errors.Is(err, doh.ErrConflict):
		return "conflict", "conflict"
	case errors.Is(err, doh.ErrPending):
		return "pending", "config_changed"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", "timeout"
	case errors.Is(err, doh.ErrInstall):
		return "install", "install"
	case errors.Is(err, doh.ErrProxy):
		return "proxy", "unavailable"
	case errors.Is(err, doh.ErrConfig), errors.Is(err, doh.ErrInvalid):
		return "config", "config"
	case errors.Is(err, doh.ErrStart):
		return "start", "start"
	case errors.Is(err, doh.ErrProbe):
		return "probe", "unavailable"
	default:
		return "unknown", "unknown"
	}
}

func (a *api) recoverDoH(ctx context.Context) bool {
	err := a.router.RecoverDoH(ctx)
	blocked := errors.Is(err, doh.ErrConflict)
	wasBlocked := a.dohBlocked.Swap(blocked)
	if blocked && !wasBlocked {
		diagnostics.Warn(ctx, "dns.recovery", "skipped", diagnostics.Reason("conflict"))
	}
	if wasBlocked && err == nil {
		diagnostics.Info(ctx, "dns.recovery", "recovered")
	}
	return err != nil && !blocked
}
