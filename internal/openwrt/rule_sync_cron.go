package openwrt

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"capybara/internal/layout"
	"capybara/internal/tasks"
)

type syncCommand string

const (
	rulesCommand       syncCommand = "sync-rules"
	hostsCommand       syncCommand = "sync-hosts"
	feedsCommand       syncCommand = "sync-dns-subscriptions"
	backupTasksCommand syncCommand = "backup-tasks"
	outletsCommand     syncCommand = "sync-proxy-outlets"
	updateDNSCommand   syncCommand = "update-dns"
)

// 命令入口, 中断恢复和时区重载共用同一组受管计划.
var syncCommands = [...]syncCommand{rulesCommand, hostsCommand, feedsCommand, backupTasksCommand, outletsCommand, updateDNSCommand}

func IsSyncCommand(name string) bool {
	return slices.Contains(syncCommands[:], syncCommand(name))
}

func hasSyncSchedule(body string) bool {
	for _, cmd := range syncCommands {
		if entry, _ := cmd.match(body); entry.enabled {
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

var (
	ErrRuleSyncChanged = errors.New("openwrt: rule sync schedule changed")
	ErrRuleSyncPending = errors.New("openwrt: rule sync schedule recovery pending")
)

type RuleSyncSchedule struct {
	Enabled  bool     `json:"enabled"`
	Revision string   `json:"revision"`
	Cron     string   `json:"cron,omitempty"`
	NextAt   int64    `json:"nextAt"`
	Timezone string   `json:"timezone,omitempty"`
	Plan     SyncPlan `json:"plan"`
	line     string
}

func (m cronManager) readRuleSync(cmd syncCommand) (cronFile, syncEntry, error) {
	file, err := readCronFile(m.path)
	if err != nil {
		return file, syncEntry{}, err
	}
	entry, err := cmd.match(file.body)
	return file, entry, err
}

// 独立执行器在同步锁内核对当前任务. 中断或停用后的旧 cron 触发保持现场.
func (c *Client) RuleSyncEnabled(hosts bool) (bool, error) {
	return c.syncEnabled(syncCommandFor(hosts))
}

// 代理订阅和分组共用一份快照和计划, 同步时一起校验成员引用.
func (c *Client) ProxyOutletSyncEnabled() (bool, error) {
	return c.syncEnabled(outletsCommand)
}

func (c *Client) ProxyOutletSyncSchedule(ctx context.Context) (RuleSyncSchedule, error) {
	return c.syncSchedule(ctx, outletsCommand)
}

func (c *Client) syncEnabled(cmd syncCommand) (bool, error) {
	m := cronManager{c, c.timezoneCronPath}
	r, _, err := m.ruleSyncRecord()
	if err != nil {
		return false, err
	}
	_, entry, err := m.readRuleSync(cmd)
	if r.pending(cmd, entry.line) {
		return false, ErrRuleSyncPending
	}
	return entry.enabled, err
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
		return RuleSyncSchedule{Cron: "conflict", Revision: Revision("conflict"), Plan: cmd.defaultPlan()}, nil
	}
	return s, err
}

func (m cronManager) inspectRuleSync(ctx context.Context, cmd syncCommand) (RuleSyncSchedule, cronFile, cronState, error) {
	file, entry, err := m.readRuleSync(cmd)
	if err != nil {
		return RuleSyncSchedule{}, file, cronState{}, err
	}
	s := RuleSyncSchedule{Enabled: entry.enabled, Plan: entry.plan, line: entry.line}
	r, _, err := m.ruleSyncRecord()
	if err != nil {
		return s, file, cronState{}, err
	}
	state, err := m.state(ctx)
	exe, probeErr := m.client.stat(layout.Bin)
	switch {
	case r.pending(cmd, entry.line):
		s.Cron = "pending"
	case err != nil && !errors.Is(err, ErrCronMissing):
		return s, file, state, err
	case errors.Is(err, ErrCronMissing) || probeErr != nil || !exe.Mode().IsRegular() || exe.Mode().Perm()&0111 == 0:
		s.Cron = "missing"
	case !state.running || !state.enabled:
		s.Cron = "stopped"
	}
	// 预览和保存使用同一路由器时区. 版本只涵盖本条计划、服务状态和时区.
	if now, zone, err := tasks.RouterTime(ctx); err == nil {
		s.Timezone = zone
		if s.Enabled && s.Cron == "" {
			s.NextAt = s.Plan.next(now)
		}
	}
	s.Revision = Revision([]any{cmd, s.line, s.Cron, state.running, state.enabled, s.Timezone})
	return s, file, state, nil
}

// 开关和修复均沿用已保存的周期.
func (c *Client) SetRuleSyncSchedule(ctx context.Context, hosts, enabled bool, expected string) error {
	return c.setSyncSchedule(ctx, syncCommandFor(hosts), enabled, expected)
}
func (c *Client) setSyncSchedule(ctx context.Context, cmd syncCommand, enabled bool, expected string) error {
	return c.writeSyncPlan(ctx, cmd, enabled, nil, expected)
}

// SetSyncPlan 只接受受管 WebDAV 命令和固定格式的计划参数.
func (c *Client) SetSyncPlan(ctx context.Context, command string, enabled bool, plan SyncPlan, expected string) error {
	cmd := syncCommand(command)
	if !IsSyncCommand(command) || cmd == updateDNSCommand || !plan.Valid() {
		return ErrCronConflict
	}
	return c.writeSyncPlan(ctx, cmd, enabled, &plan, expected)
}

func (c *Client) writeSyncPlan(ctx context.Context, cmd syncCommand, enabled bool, plan *SyncPlan, expected string) error {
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
	if s.Cron == "pending" {
		return ErrRuleSyncPending
	}
	if enabled && s.Cron == "missing" {
		return ErrCronMissing
	}
	if plan == nil {
		plan = &s.Plan
	}
	if !layout.TrustedDir(filepath.Dir(m.path)) {
		return ErrCronConflict
	}
	line := s.line
	if enabled != s.Enabled || *plan != s.Plan {
		line = cmd.planLine(*plan, enabled)
	} else if !enabled || s.Cron == "" {
		return nil
	}
	next := replaceSyncLine(file, s.line, line)
	if !s.Enabled && !enabled {
		// 仅修改停用计划的参数时只需原子替换注释, 保持 cron 的运行状态.
		if err := replaceCronFile(m.path, file, next); err != nil {
			return err
		}
		if err := syncConfigDir(filepath.Dir(m.path)); err != nil {
			return err
		}
		_, current, err := m.readRuleSync(cmd)
		if err != nil {
			return err
		}
		if current.line != line {
			return ErrCronConflict
		}
		return nil
	}
	r := ruleSyncRecord{
		Command: cmd, Before: s.Enabled, After: enabled, Original: Revision(file.body),
		Running: state.running, Enabled: state.enabled, BeforeLine: Revision(s.line), AfterLine: Revision(line),
	}
	if err := m.saveRuleSync(r); err != nil {
		return errors.Join(ErrRuleSyncPending, err)
	}
	err = m.commit(ctx, file, next, state, r.activateCron())
	if errors.Is(err, ErrCronRollback) {
		return errors.Join(ErrRuleSyncPending, err)
	}
	if check := m.finishRuleSync(context.WithoutCancel(ctx), r, err == nil); check != nil {
		return errors.Join(ErrRuleSyncPending, check, err)
	}
	return err
}

func replaceSyncLine(file cronFile, old, line string) cronFile {
	if old != "" {
		before, after, _ := strings.Cut(file.body, old)
		if line == "" {
			after = strings.TrimPrefix(after, "\n")
		}
		file.body = before + line + after
	} else if line != "" {
		file.exists = true
		if file.body != "" && !strings.HasSuffix(file.body, "\n") {
			file.body += "\n"
		}
		file.body += line + "\n"
	}
	return file
}
