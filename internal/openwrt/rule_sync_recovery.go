package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/atomicfile"
	"capybara/internal/layout"
)

const (
	ruleSyncJournal = ".capybara-sync-rules.pending"
	ruleSyncCleanup = ".capybara-sync-rules.cleanup"
)

type ruleSyncRecord struct {
	Command          syncCommand
	Before, After    bool
	Running, Enabled bool
	Original         string
	Daily            bool   `json:",omitempty"`
	BeforeLine       string `json:",omitempty"`
	AfterLine        string `json:",omitempty"`
}

// 替换任务表到重载完成之间, 原来的每小时触发仍可能到达.
func (r ruleSyncRecord) pending(cmd syncCommand, line string) bool {
	return r.Command == cmd || line != "" && cmd.previousLine() != "" &&
		(line == cmd.previousLine() || r.Daily && line == cmd.line())
}

// 旧事务只记录开关. 新事务还核对受管行版本, 区分开关相同的周期变更和手工调整.
func (r ruleSyncRecord) matches(entry syncEntry, after bool) bool {
	enabled, version := r.Before, r.BeforeLine
	if after {
		enabled, version = r.After, r.AfterLine
	}
	return entry.enabled == enabled && (version == "" || version == Revision(entry.line))
}

// 已开启的任务只改周期时, 保留管理员暂停的 cron 或关闭的自启.
// 显式开启和修复仍负责启动服务. 中断后按原操作的范围恢复.
func (r ruleSyncRecord) activateCron() bool {
	editing := r.Before && r.After && r.BeforeLine != r.AfterLine
	return r.After && (!editing || r.Running && r.Enabled)
}

func (m cronManager) saveRuleSync(r ruleSyncRecord) error {
	data, _ := json.Marshal(r)
	return installManagedFile(filepath.Join(filepath.Dir(m.path), ruleSyncJournal), string(data))
}

func (m cronManager) ruleSyncRecord() (ruleSyncRecord, string, error) {
	var r ruleSyncRecord
	var phase string
	for _, name := range []string{ruleSyncJournal, ruleSyncCleanup} {
		path := filepath.Join(filepath.Dir(m.path), name)
		_, err := readManagedFile(path, inspectPrivateRecord, 512, func(data []byte) bool {
			if phase != "" || json.Unmarshal(data, &r) != nil {
				return false
			}
			canonical, _ := json.Marshal(r)
			if string(data) != string(canonical) || !ValidRevision(r.Original) {
				return false
			}
			if r.Daily {
				return r == (ruleSyncRecord{Daily: true, Original: r.Original})
			}
			validLines := r.BeforeLine == "" && r.AfterLine == "" || ValidRevision(r.BeforeLine) && ValidRevision(r.AfterLine)
			return IsSyncCommand(string(r.Command)) && (r.Before || r.After) && validLines
		})
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrInvalid) {
			return r, "", ErrCronConflict
		}
		if err != nil {
			return r, "", err
		}
		phase = name
	}
	return r, phase, nil
}

func (c *Client) RecoverRuleSyncSchedule(ctx context.Context) error {
	unlock, err := lockTimezone(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	m := cronManager{c, c.timezoneCronPath}
	if err := m.resumeRuleSync(ctx); err != nil {
		return err
	}
	return m.upgradeSyncSchedules(ctx, ruleSyncRecord{})
}

// 以原子替换的任务表为提交点. 重试先核对实际命令, 只处理服务状态和残余记录.
func (m cronManager) resumeRuleSync(ctx context.Context) error {
	r, phase, err := m.ruleSyncRecord()
	if err != nil || phase == "" {
		return err
	}
	if phase == ruleSyncCleanup {
		return m.cleanRuleSync(r)
	}
	if r.Daily {
		return m.upgradeSyncSchedules(ctx, r)
	}
	file, entry, err := m.readRuleSync(r.Command)
	if err != nil {
		return err
	}
	enabled := entry.enabled
	applied := r.matches(entry, true)
	if !applied && !r.matches(entry, false) {
		return ErrCronConflict
	}
	var deps []string
	if enabled && applied {
		deps = []string{layout.Bin}
	}
	state, err := m.state(ctx, deps...)
	if err != nil && !(errors.Is(err, ErrCronMissing) && !enabled) {
		return err
	}
	switch {
	case !applied:
		// 只有原任务表完整保留时才撤销上次启动的服务, 保护之后新增的计划.
		if Revision(file.body) == r.Original && err == nil {
			if !m.restore(ctx, cronState{running: r.Running, enabled: r.Enabled}, true) {
				return ErrCronRollback
			}
		} else if state.running {
			if err := m.start(ctx, "reload"); err != nil {
				return err
			}
		}
	case !enabled && r.Running && !state.running && err == nil:
		if err := m.start(ctx, "start"); err != nil {
			return err
		}
	default:
		if err := m.apply(ctx, state, r.activateCron(), r.Before != r.After || r.BeforeLine != r.AfterLine); err != nil {
			return err
		}
	}
	return m.finishRuleSync(ctx, r, applied)
}

func (m cronManager) finishRuleSync(ctx context.Context, r ruleSyncRecord, applied bool) error {
	if applied && r.activateCron() {
		state, err := m.state(ctx, layout.Bin)
		if err != nil {
			return err
		}
		if !state.running || !state.enabled {
			return ErrCronStopped
		}
	}
	_, entry, err := m.readRuleSync(r.Command)
	if err != nil {
		return err
	}
	if !r.matches(entry, applied) {
		return ErrCronConflict
	}
	return m.completeRuleSync(r)
}

func (m cronManager) completeRuleSync(r ruleSyncRecord) error {
	dir := filepath.Dir(m.path)
	if err := syncConfigDir(dir); err != nil {
		return err
	}
	// 服务和任务表均已确认. 中断后仅清理记录, 保留管理员此后调整的服务状态.
	if err := atomicfile.RenameNew(filepath.Join(dir, ruleSyncJournal), filepath.Join(dir, ruleSyncCleanup)); err != nil {
		return err
	}
	return m.cleanRuleSync(r)
}

func (m cronManager) cleanRuleSync(r ruleSyncRecord) error {
	dir := filepath.Dir(m.path)
	if err := syncConfigDir(dir); err != nil {
		return err
	}
	actual, phase, err := m.ruleSyncRecord()
	if err != nil {
		return err
	}
	if actual != r || phase != ruleSyncCleanup {
		return ErrCronConflict
	}
	if err := os.Remove(filepath.Join(dir, phase)); err != nil {
		return err
	}
	return syncConfigDir(dir)
}
