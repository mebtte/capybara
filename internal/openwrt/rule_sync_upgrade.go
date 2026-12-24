package openwrt

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"capybara/internal/layout"
)

func (cmd syncCommand) previousLine() string {
	switch cmd {
	case rulesCommand, hostsCommand:
		return cmd.lineAt("0 * * * *")
	case backupTasksCommand:
		return cmd.lineAt("7 * * * *")
	}
	return ""
}

// 已开启的旧计划在原位置一次替换, 保留其它任务和 cron 原有的运行及自启状态.
// 中断后按最新任务表重新核对每一项, 已经完成替换时只需补做重载.
func (m cronManager) upgradeSyncSchedules(ctx context.Context, r ruleSyncRecord) error {
	file, err := readCronFile(m.path)
	if err != nil {
		return err
	}
	next := file
	var changed []syncCommand
	for _, cmd := range syncCommands {
		previous := cmd.previousLine()
		if previous == "" || !strings.Contains(file.body, previous) {
			continue
		}
		if entry, err := cmd.match(file.body); err == nil && entry.line == previous {
			next.body = strings.Replace(next.body, previous, cmd.line(), 1)
			changed = append(changed, cmd)
		}
	}
	if file == next && !r.Daily {
		return nil
	}
	if !layout.TrustedDir(filepath.Dir(m.path)) {
		return ErrCronConflict
	}
	if err := m.resumeTimezone(ctx); err != nil {
		return err
	}
	state, err := m.state(ctx)
	if err != nil && !errors.Is(err, ErrCronMissing) {
		return err
	}
	if !r.Daily {
		r = ruleSyncRecord{Daily: true, Original: Revision(file.body)}
		if err := m.saveRuleSync(r); err != nil {
			return err
		}
	}
	if err := m.commitReload(ctx, file, next, state, false, true); err != nil {
		return err
	}
	current, err := readCronFile(m.path)
	if err != nil {
		return err
	}
	// 管理员可能在重载期间新增其它任务, 只确认本轮迁移的行.
	for _, cmd := range changed {
		if entry, err := cmd.match(current.body); err != nil || entry.line != cmd.line() {
			return ErrCronConflict
		}
	}
	return m.completeRuleSync(r)
}
