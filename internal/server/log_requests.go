package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"capybara/internal/diagnostics"
)

type auditResponse struct {
	http.ResponseWriter
	action    string
	status    int
	onFailure func()
}

// 让 ResponseController 可透过日志包装器设置测速和配置写入超时.
func (w *auditResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *auditResponse) WriteHeader(code int) {
	if w.status == 0 && code >= 200 {
		w.status = code
		// 错误响应发送前确定关联的日志编号, 便于前端定位合并后的故障.
		if code >= 400 && w.onFailure != nil {
			w.onFailure()
		}
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *auditResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return w.ResponseWriter.Write(data)
}
func (a *api) observe(w http.ResponseWriter, r *http.Request, next http.Handler) {
	start := time.Now()
	ctx := diagnostics.NewRequest(a.logs.Context(r.Context()))
	w.Header().Set("X-Request-ID", diagnostics.RequestID(ctx))
	event := &auditResponse{ResponseWriter: w, action: requestAction(r)}
	event.onFailure = func() { a.record(ctx, r, event, start) }
	defer func() {
		if cause := recover(); cause != nil {
			// panic 值可能包含用户数据. 只报告异常类型和编号, 已开始的流式响应交给 net/http 中止.
			if cause == http.ErrAbortHandler {
				panic(cause)
			}
			diagnostics.Error(ctx, "http.panic", "failed", diagnostics.Elapsed(start))
			if event.status != 0 {
				panic(http.ErrAbortHandler)
			}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if event.status < 400 {
			a.record(ctx, r, event, start)
		}
	}()
	next.ServeHTTP(event, r.WithContext(ctx))
}

func (a *api) record(ctx context.Context, r *http.Request, event *auditResponse, start time.Time) {
	action, status := event.action, event.status
	if status == 0 {
		status = http.StatusOK
	}
	if status == 401 && r.Method == http.MethodGet && r.URL.Path == sessionPath && sessionID(r) == "" {
		return
	}
	if ctx.Err() == context.Canceled && r.Method == http.MethodGet {
		return
	}
	poll := r.Method == http.MethodGet || action == "speed.test" || action == "tasks.history" || action == "tasks.read" || action == "tasks.preview"
	attrs := []slog.Attr{slog.Int("status", status), diagnostics.Elapsed(start)}
	if status >= 400 {
		reason := failureReason(action, status)
		if status == http.StatusServiceUnavailable && event.Header().Get("X-Capybara-Reboot-Pending") == "1" {
			reason = "reboot_pending"
		}
		if action == "traffic.reset" && status == 412 && event.Header().Get("X-Capybara-Reset-Changed") == "1" {
			reason = "conflict"
		}
		if poll || status == 429 || status == 403 || action == "http.request" {
			logID, n := a.repeats.record(action, status, time.Now(), diagnostics.RequestID(ctx))
			if n == 0 {
				event.Header().Set("X-Log-Request-ID", logID)
				return
			}
			if n > 1 {
				attrs = append(attrs, slog.Int("count", n))
			}
		}
		attrs = append(attrs, diagnostics.Reason(reason))
		if status >= 500 {
			diagnostics.Error(ctx, action, "failed", attrs...)
		} else {
			diagnostics.Warn(ctx, action, "rejected", attrs...)
		}
		return
	}
	if _, n := a.repeats.record(action, 0, time.Now(), ""); n > 0 {
		diagnostics.Info(ctx, action, "recovered", slog.Int("count", n))
	}
	if status == http.StatusAccepted && (action == "traffic.setup" || action == "traffic.repair" || action == "dns.setup" ||
		r.URL.Path == sessionPath+"/update" || r.URL.Path == sessionPath+"/firmware") {
		return
	}
	if time.Since(start) >= 2*time.Second && action != "speed.test" {
		diagnostics.Warn(ctx, action, "slow", attrs...)
	} else if !poll {
		diagnostics.Info(ctx, action, "success", attrs...)
	} else if action != "service.logs" && action != "speed.test" {
		diagnostics.Debug(ctx, action, "success", attrs...)
	}
}
