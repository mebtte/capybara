package server

import (
	"context"

	"capybara/internal/diagnostics"
)

// 启动和用户完成 nlbwmon 设置时确保受管计划存在. 每轮重试由现有的系统任务调度器加锁.
func (a *api) scheduleTraffic(ctx context.Context) {
	if a.runtime.SampleTraffic != nil {
		a.runtime.SampleTraffic(ctx)
	}
	if a.runtime.ScheduleTraffic == nil {
		return
	}
	if _, retry := a.checkSchedule(ctx, true, ""); retry {
		a.scheduleRecovery(recoverArchive)
	}
}

func (a *api) retryArchive(ctx context.Context) bool {
	job := &a.setup
	job.mu.Lock()
	m := &job.archive
	if job.stopping || m.issue == nil || !m.issue.Retrying {
		job.mu.Unlock()
		return false
	}
	if job.done != nil {
		job.mu.Unlock()
		return true
	}
	expected := m.expected
	job.done = make(chan struct{})
	m.status = setupStatus{State: "running"}
	job.mu.Unlock()

	result, retry := a.checkSchedule(ctx, true, expected)
	job.complete(&m.status, result, nil)
	return retry
}

func (a *api) repairArchive(ctx context.Context, issue archiveIssue, finish func()) {
	// 冲突、缺少依赖或无法核实原值时, "重新检查" 只读取系统. 新动作由用户另行确认.
	apply := false
	switch issue.Reason {
	case "absent", "stopped", "disabled", "apply":
		apply = true
	}
	result, retry := a.checkSchedule(ctx, apply, issue.Revision)
	switch result.State {
	case "success":
		diagnostics.Info(ctx, "traffic.repair", "success")
	case "changed":
		diagnostics.Warn(ctx, "traffic.repair", "skipped", diagnostics.Reason("conflict"))
	case "failed":
		diagnostics.Warn(ctx, "traffic.repair", "failed", diagnostics.Reason(archiveReason(result.Reason)))
	}
	if retry && apply {
		a.scheduleRecovery(recoverArchive)
	}
	a.setup.complete(&a.setup.archive.status, result, finish)
}
