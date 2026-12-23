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

type syncCommand string

const (
	rulesCommand       syncCommand = "sync-rules"
	hostsCommand       syncCommand = "sync-hosts"
	feedsCommand       syncCommand = "sync-dns-subscriptions"
	backupTasksCommand syncCommand = "backup-tasks"
	updateDNSCommand   syncCommand = "update-dns"
)

// 命令入口, 中断恢复和时区重载共用同一组受管计划.
var syncCommands = [...]syncCommand{rulesCommand, hostsCommand, feedsCommand, backupTasksCommand, updateDNSCommand}

func IsSyncCommand(name string) bool {
	return slices.Contains(syncCommands[:], syncCommand(name))
}

func hasSyncSchedule(body string) bool {
	for _, cmd := range syncCommands {
		if line, _ := cmd.match(body); line != "" {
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

// 写入和下次运行预览共用路由器本地时间. 每日任务错开执行, 订阅仍按小时检查.
func (cmd syncCommand) expression() string {
	switch cmd {
	case rulesCommand:
		return "0 0 * * *"
	case hostsCommand:
		return "3 0 * * *"
	case backupTasksCommand:
		return "7 0 * * *"
	default:
		return "0 * * * *"
	}
}

func (cmd syncCommand) line() string {
	return cmd.lineAt(cmd.expression())
}

func (cmd syncCommand) lineAt(expression string) string {
	return expression + " " + layout.Bin + " " + string(cmd) + " # capybara-" + string(cmd) + "-v1"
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

// 新旧版本都只识别唯一的完整受管行, 重复条目和管理员修改留给用户核对.
func (cmd syncCommand) match(body string) (string, error) {
	var found string
	for line := range strings.SplitSeq(body, "\n") {
		if strings.Contains(line, "# capybara-"+string(cmd)) || strings.Contains(line, layout.Bin+" "+string(cmd)) {
			if found != "" || line != cmd.line() && line != cmd.previousLine() {
				return "", ErrCronConflict
			}
			found = line
		}
	}
	return found, nil
}

func (m cronManager) readRuleSync(cmd syncCommand) (cronFile, string, error) {
	file, err := readCronFile(m.path)
	if err != nil {
		return file, "", err
	}
	line, err := cmd.match(file.body)
	return file, line, err
}

// 独立执行器在同步锁内核对当前任务. 中断或停用后的旧 cron 触发保持现场.
func (c *Client) RuleSyncEnabled(hosts bool) (bool, error) {
	return c.syncEnabled(syncCommandFor(hosts))
}
func (c *Client) syncEnabled(cmd syncCommand) (bool, error) {
	m := cronManager{c, c.timezoneCronPath}
	r, _, err := m.ruleSyncRecord()
	if err != nil {
		return false, err
	}
	_, line, err := m.readRuleSync(cmd)
	if r.pending(cmd, line) {
		return false, ErrRuleSyncPending
	}
	return line != "", err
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
	next, err := tasks.Preview([]tasks.Plan{{Kind: "cron", Enabled: true, Cron: cmd.expression()}}, now)
	if err != nil || len(next) == 0 {
		return 0
	}
	return next[0]
}

func (m cronManager) inspectRuleSync(ctx context.Context, cmd syncCommand) (RuleSyncSchedule, cronFile, cronState, error) {
	file, line, err := m.readRuleSync(cmd)
	if err != nil {
		return RuleSyncSchedule{}, file, cronState{}, err
	}
	s := RuleSyncSchedule{Enabled: line != ""}
	r, _, err := m.ruleSyncRecord()
	if err != nil {
		return s, file, cronState{}, err
	}
	state, err := m.state(ctx)
	exe, probeErr := m.client.stat(layout.Bin)
	switch {
	case r.pending(cmd, line):
		s.Cron = "pending"
	case err != nil && !errors.Is(err, ErrCronMissing):
		return s, file, state, err
	case errors.Is(err, ErrCronMissing) || probeErr != nil || !exe.Mode().IsRegular() || exe.Mode().Perm()&0111 == 0:
		s.Cron = "missing"
	case !state.running || !state.enabled:
		s.Cron = "stopped"
	}
	// 版本只覆盖受管命令及服务状态, 无关的任务表变化和下次运行时间独立于开关.
	s.Revision = Revision([]any{cmd, line, s.Cron, state.running, state.enabled})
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
	if s.Cron == "pending" {
		return ErrRuleSyncPending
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
