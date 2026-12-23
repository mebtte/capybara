package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/proxy"
)

type proxyTask struct {
	mu        sync.Mutex
	task      proxy.Task
	done      chan struct{}
	stopping  bool
	uploading atomic.Bool
}

func (t *proxyTask) current() proxy.Task {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.task.State == "" {
		return proxy.Task{State: "idle"}
	}
	return t.task
}

func (t *proxyTask) stop() {
	t.mu.Lock()
	t.stopping = true
	done := t.done
	t.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (a *api) startProxy(w http.ResponseWriter, r *http.Request, q proxy.Command, body io.ReadCloser) {
	// 任务接手上传文件与重启保护锁, 异步安装期间仍能读取状态.
	defer func() {
		if body != nil {
			body.Close()
		}
	}()
	if err := a.proxy.Check(q); err != nil {
		proxyError(w, err)
		return
	}
	t := &a.proxyTask
	t.mu.Lock()
	if t.stopping || t.done != nil {
		t.mu.Unlock()
		proxyError(w, proxy.ErrBusy)
		return
	}
	mode := packageChange
	switch q.Action {
	case "check-update", "refresh", "test", "refresh-rules":
		mode = sharedChange
	}
	finish := a.beginActivity(w, mode)
	if finish == nil {
		t.mu.Unlock()
		proxyError(w, proxy.ErrBusy)
		return
	}
	t.done = make(chan struct{})
	t.task = proxy.Task{State: "running", Action: q.Action, Progress: "正在处理代理服务"}
	t.mu.Unlock()
	go a.runProxy(context.WithoutCancel(r.Context()), q, body, finish)
	body = nil
	a.writeProxyState(w, r, http.StatusAccepted)
}

func (a *api) runProxy(ctx context.Context, q proxy.Command, body io.ReadCloser, finish func()) {
	if body != nil {
		defer body.Close()
	}
	timeout := 5 * time.Minute
	switch q.Action {
	case "check-update":
		timeout = 30 * time.Second
	case "install", "update":
		// 在线安装和更新为内核下载单独留出时间, 下载结束后仍需安装依赖和核验服务.
		timeout += proxy.DownloadTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t := &a.proxyTask
	if q.Action == "uninstall" {
		a.sampleProxyUsage(ctx)
	}
	err := a.proxy.Execute(ctx, q, body, func(p proxy.Progress) {
		t.mu.Lock()
		t.task.Progress, t.task.Downloaded = p.Message, p.Downloaded
		t.mu.Unlock()
	})
	a.proxyResult(err)
	result := proxy.Task{State: "success", Action: q.Action}
	if err != nil {
		result.State = "failed"
		result.Reason = proxyMessage(err)
		diagnostics.Error(ctx, "proxy.task", "failed", diagnostics.Reason("unavailable"))
	} else {
		switch q.Action {
		case "install", "upload", "start", "repair", "stop", "update", "rollback", "uninstall":
			a.sampleProxyUsage(ctx)
		}
		diagnostics.Info(ctx, "proxy.task", "success")
	}
	t.mu.Lock()
	finish()
	t.task = result
	close(t.done)
	t.done = nil
	t.mu.Unlock()
}

func (a *api) proxyResult(err error) {
	a.proxyReads.clear()
	if a.proxy.Pending() || a.proxyBlocked.Load() {
		if errors.Is(err, proxy.ErrConflict) {
			a.proxyBlocked.Store(true)
			return
		}
		a.scheduleRecovery(recoverProxy)
	}
}
func (a *api) recoverProxy(ctx context.Context) bool {
	err := a.proxy.Recover(ctx)
	blocked := errors.Is(err, proxy.ErrConflict)
	a.proxyBlocked.Store(blocked)
	return err != nil && !blocked
}
