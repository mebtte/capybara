package openwrt

import (
	"context"
	"errors"
)

type archiveCron struct {
	file, next cronFile
	state      cronState
	pending    bool
}

func (m cronManager) inspectTraffic(ctx context.Context, target archiveTarget, expected string, job *archiveCron) (ArchiveSchedule, error) {
	var err error
	job.file, err = readCronFile(m.path)
	if errors.Is(err, ErrCronConflict) {
		return archiveIssue("conflict", expected, target)
	}
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	body, lines, err := target.plan(job.file.body)
	if err != nil {
		return archiveIssue("conflict", expected, target, lines)
	}
	job.next = cronFile{exists: true, body: body}
	job.pending, err = m.trafficPending()
	if errors.Is(err, ErrCronConflict) {
		return archiveIssue("conflict", expected, target, lines)
	}
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	job.state, err = m.state(ctx, "/usr/bin/capybara", "/usr/bin/logger")
	if errors.Is(err, ErrCronMissing) {
		return archiveIssue("missing", expected, target, lines)
	}
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	var reason string
	switch {
	case job.file != job.next:
		reason = "absent"
	case !job.state.running:
		reason = "stopped"
	case !job.state.enabled:
		reason = "disabled"
	case job.pending:
		reason = "apply"
	default:
		return ArchiveSchedule{}, nil
	}
	return archiveIssue(reason, expected, target, lines, job.state.running, job.state.enabled)
}

func (m cronManager) ensureTraffic(ctx context.Context, target archiveTarget, apply bool, expected string) (ArchiveSchedule, error) {
	if !validTrafficPath(target.Path) {
		return archiveIssue("config", expected, target)
	}
	unlock, err := lockCron(ctx)
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	defer unlock()
	var job archiveCron
	issue, err := m.inspectTraffic(ctx, target, expected, &job)
	repairable := issue.Reason == "absent" || issue.Reason == "stopped" || issue.Reason == "disabled" || issue.Reason == "apply"
	if err != nil || !apply || !repairable {
		return issue, err
	}
	commitErr := m.commitTraffic(ctx, job)
	if errors.Is(commitErr, ErrCronRollback) {
		// 回滚失败后需要重新读取现场, 下一次修复以用户重新核对的状态为准.
		failed, _ := archiveIssue("rollback", "", issue.Revision)
		return failed, commitErr
	}
	if commitErr != nil && !errors.Is(commitErr, ErrCronConflict) {
		// 回滚成功后沿用原快照, 下一次重试必须先核对原计划和服务状态.
		issue.Reason = "apply"
		return issue, commitErr
	}
	// 核对任务, 运行状态和自启. 检测到同时发生的外部编辑时, 交由用户再次确认.
	current, err := m.inspectTraffic(ctx, target, "", &job)
	if err != nil {
		issue.Reason = "apply"
		return issue, err
	}
	// 原子替换前若只有无关任务变化, 下次重试从最新任务表补齐流量计划.
	if errors.Is(commitErr, ErrCronConflict) && current.Revision == issue.Revision {
		issue.Reason = "apply"
		return issue, commitErr
	}
	if current.Reason != "" {
		return current, ErrTrafficSetupChanged
	}
	return ArchiveSchedule{}, nil
}
