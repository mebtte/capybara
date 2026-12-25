package openwrt

import (
	"context"
	"path/filepath"
	"strings"
)

const statusHistoryReload = "capybara-status-history-reload-v1\n"

var statusHistoryCommand = trafficCommand{"* *", "sample-status", "# capybara-status-sample"}

// EnsureStatusHistorySchedule 只维护状态采样任务, 与 WAN 日统计和归档各自核对.
func (c *Client) EnsureStatusHistorySchedule(ctx context.Context, path string) error {
	path, err := filepath.Abs(path)
	if err != nil || !persistentTrafficTarget(path) {
		return ErrTrafficConfig
	}
	return (cronManager{c, RootCrontabPath}).ensureStatusHistory(ctx, path)
}

func (m cronManager) ensureStatusHistory(ctx context.Context, path string) error {
	unlock, err := lockCron(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	var job cronChange
	job.file, err = readCronFile(m.path)
	if err != nil {
		return err
	}
	line := statusHistoryCommand.line(path)
	lines := statusHistoryCommand.lines(job.file.body)
	job.next = job.file
	switch {
	case len(lines) > 1 || len(lines) == 1 && lines[0] != line:
		return ErrCronConflict
	case len(lines) == 0:
		body := job.file.body
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		job.next = cronFile{exists: true, body: body + line + "\n"}
	}
	marker := filepath.Join(filepath.Dir(m.path), ".capybara-status-history.pending")
	job.pending, err = managedCronPending(marker, statusHistoryReload)
	if err != nil {
		return err
	}
	job.state, err = m.state(ctx, "/usr/bin/capybara", "/usr/bin/logger")
	if err != nil {
		return err
	}
	if err := m.commitManagedCron(ctx, job, marker, statusHistoryReload); err != nil {
		return err
	}
	return statusHistoryCommand.checkTarget(path, m.path)
}

func CheckStatusHistoryTarget(path string) error {
	return statusHistoryCommand.checkTarget(path, RootCrontabPath)
}
