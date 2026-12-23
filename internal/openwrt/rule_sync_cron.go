package openwrt

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"capybara/internal/layout"
	"capybara/internal/tasks"
)

const ruleSyncHour = "0 * * * *"

type syncCommand string

const (
	rulesCommand       syncCommand = "sync-rules"
	hostsCommand       syncCommand = "sync-hosts"
	feedsCommand       syncCommand = "sync-dns-subscriptions"
	backupTasksCommand syncCommand = "backup-tasks"
	updateDNSCommand   syncCommand = "update-dns"
)

// 命令入口, 中断恢复和时区重载共用同一组每小时计划.
var syncCommands = [...]syncCommand{rulesCommand, hostsCommand, feedsCommand, backupTasksCommand, updateDNSCommand}

func IsSyncCommand(name string) bool {
	return slices.Contains(syncCommands[:], syncCommand(name))
}

func hasSyncSchedule(body string) bool {
	for _, cmd := range syncCommands {
		if present, _ := cmd.present(body); present {
			return true
		}
	}
	return false
}

func syncCommandFor(hosts bool) syncCommand {
	if hosts {
		return hostsCommand
	}
	return rulesCommand
}

func (cmd syncCommand) expression() string {
	// 任务备份错开整点重启和规则同步, 预览与 crond 读取同一表达式.
	if cmd == backupTasksCommand {
		return "7 * * * *"
	}
	return ruleSyncHour
}

func (cmd syncCommand) line() string {
	return cmd.expression() + " " + layout.Bin + " " + string(cmd) + " # capybara-" + string(cmd) + "-v1"
}

var (
	ErrRuleSyncChanged = errors.New("openwrt: rule sync schedule changed")
	ErrRuleSyncPending = errors.New("openwrt: rule sync schedule recovery pending")
)

type RuleSyncSchedule struct {
	Enabled  bool   `json:"enabled"`
	Revision string `json:"revision"`
	Cron     string `json:"cron,omitempty"`
	NextAt   int64  `json:"nextAt"`
}

// 启用状态以实际任务表中的完整命令为准. 修改过的计划和重复条目留给管理员核对.
func (cmd syncCommand) present(body string) (bool, error) {
	found := false
	for line := range strings.SplitSeq(body, "\n") {
		if strings.Contains(line, "# capybara-"+string(cmd)) || strings.Contains(line, layout.Bin+" "+string(cmd)) {
			if found || line != cmd.line() {
				return false, ErrCronConflict
			}
			found = true
		}
	}
	return found, nil
}

func (m cronManager) readRuleSync(cmd syncCommand) (cronFile, bool, error) {
	file, err := readCronFile(m.path)
	if err != nil {
		return file, false, err
	}
	enabled, err := cmd.present(file.body)
	return file, enabled, err
}

// 独立执行器在同步锁内核对当前任务. 中断或停用后的旧 cron 触发保持现场.
func (c *Client) RuleSyncEnabled(hosts bool) (bool, error) {
	return c.syncEnabled(syncCommandFor(hosts))
}
func (c *Client) syncEnabled(cmd syncCommand) (bool, error) {
	m := cronManager{c, c.timezoneCronPath}
	if r, phase, err := m.ruleSyncRecord(); err != nil {
		return false, err
	} else if phase != "" && r.Command == cmd {
		return false, ErrRuleSyncPending
	}
	_, enabled, err := m.readRuleSync(cmd)
	return enabled, err
}

func (c *Client) RuleSyncSchedule(ctx context.Context, hosts bool) (RuleSyncSchedule, error) {
	return c.syncSchedule(ctx, syncCommandFor(hosts))
}
func (c *Client) syncSchedule(ctx context.Context, cmd syncCommand) (RuleSyncSchedule, error) {
	unlock, err := lockCron(ctx)
	if err != nil {
		return RuleSyncSchedule{}, err
	}
	defer unlock()
	m := cronManager{c, c.timezoneCronPath}
	s, _, _, err := m.inspectRuleSync(ctx, cmd)
	if errors.Is(err, ErrCronConflict) {
		return RuleSyncSchedule{Cron: "conflict", Revision: Revision("conflict")}, nil
	}
	if err == nil && s.Enabled && s.Cron == "" {
		// 预览沿用路由器本地时区, 支持半小时和 45 分钟的 UTC 偏移.
		if now, _, readErr := tasks.RouterTime(ctx); readErr == nil {
			s.NextAt = cmd.next(now)
		}
	}
	return s, err
}

func (cmd syncCommand) next(now time.Time) int64 {
	next, err := tasks.Preview([]tasks.Plan{{Kind: "hour", Enabled: true, Cron: cmd.expression()}}, now)
	if err != nil || len(next) == 0 {
		return 0
	}
	return next[0]
}

func (m cronManager) inspectRuleSync(ctx context.Context, cmd syncCommand) (RuleSyncSchedule, cronFile, cronState, error) {
	file, enabled, err := m.readRuleSync(cmd)
	if err != nil {
		return RuleSyncSchedule{}, file, cronState{}, err
	}
	s := RuleSyncSchedule{Enabled: enabled}
	r, phase, err := m.ruleSyncRecord()
	if err != nil {
		return s, file, cronState{}, err
	}
	state, err := m.state(ctx)
	exe, probeErr := m.client.stat(layout.Bin)
	switch {
	case phase != "" && r.Command == cmd:
		s.Cron = "pending"
	case err != nil && !errors.Is(err, ErrCronMissing):
		return s, file, state, err
	case errors.Is(err, ErrCronMissing) || probeErr != nil || !exe.Mode().IsRegular() || exe.Mode().Perm()&0111 == 0:
		s.Cron = "missing"
	case !state.running || !state.enabled:
		s.Cron = "stopped"
	}
	// 版本只覆盖受管命令及服务状态, 无关的任务表变化和下次运行时间独立于开关.
	s.Revision = Revision([]any{cmd, s.Enabled, s.Cron, state.running, state.enabled})
	return s, file, state, nil
}

// 启用和“启动并启用 cron”共用入口. 停用只撤销本功能的受管行.
func (c *Client) SetRuleSyncSchedule(ctx context.Context, hosts, enabled bool, expected string) error {
	return c.setSyncSchedule(ctx, syncCommandFor(hosts), enabled, expected)
}
func (c *Client) setSyncSchedule(ctx context.Context, cmd syncCommand, enabled bool, expected string) error {
	unlock, err := lockTimezone(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	m := cronManager{c, c.timezoneCronPath}
	if err := m.resumeTimezone(ctx); err != nil {
		return err
	}
	if err := m.resumeRuleSync(ctx); err != nil {
		return errors.Join(ErrRuleSyncPending, err)
	}
	s, file, state, err := m.inspectRuleSync(ctx, cmd)
	if err != nil {
		return err
	}
	if expected != s.Revision {
		return ErrRuleSyncChanged
	}
	if enabled && s.Cron == "missing" {
		return ErrCronMissing
	}
	if enabled == s.Enabled && (!enabled || s.Cron == "") {
		return nil
	}
	if !layout.TrustedDir(filepath.Dir(m.path)) {
		return ErrCronConflict
	}
	next := file
	if !enabled {
		before, after, _ := strings.Cut(file.body, cmd.line())
		next.body = before + strings.TrimPrefix(after, "\n")
	} else if !s.Enabled {
		next.exists = true
		if next.body != "" && !strings.HasSuffix(next.body, "\n") {
			next.body += "\n"
		}
		next.body += cmd.line() + "\n"
	}
	r := ruleSyncRecord{Command: cmd, Before: s.Enabled, After: enabled, Original: Revision(file.body), Running: state.running, Enabled: state.enabled}
	if err := m.saveRuleSync(r); err != nil {
		return errors.Join(ErrRuleSyncPending, err)
	}
	err = m.commit(ctx, file, next, state, enabled)
	if errors.Is(err, ErrCronRollback) {
		return errors.Join(ErrRuleSyncPending, err)
	}
	if check := m.finishRuleSync(context.WithoutCancel(ctx), r, err == nil); check != nil {
		return errors.Join(ErrRuleSyncPending, check, err)
	}
	return err
}
