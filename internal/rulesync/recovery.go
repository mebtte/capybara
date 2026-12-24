package rulesync

import (
	"context"
	"errors"

	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

// 只在应用远端数据需要修改本机时写入. 已提交的目标和原值分别对应不同的合并基线.
type pending struct {
	Before string `json:"before"`
	Target []item `json:"target"`
	Remote []item `json:"remote"`
}

func (j Job) validPending(p *pending) bool {
	return openwrt.ValidRevision(p.Before) && j.validate(p.Target) == nil && j.validate(p.Remote) == nil
}

func (j Job) recoverLocal(ctx context.Context, s *saved) error {
	p := s.Pending
	if p == nil {
		return nil
	}
	current, rev, err := j.local(ctx, s)
	if err != nil {
		return err
	}
	if j.equalRules(current, p.Target) {
		// UCI 原子提交后可能还没重载 dnsmasq, 原有 SetHosts 重试会补做此步.
		if j.resource == webdav.Hosts && !j.extended() {
			if err := j.apply(ctx, p.Before, p.Target); err != nil {
				return err
			}
		}
		s.Base = p.Remote
	} else if rev != p.Before {
		// 无法确定新编辑发生在提交之前还是之后, 逐项确认差异再恢复自动同步.
		s.Review = true
		s.Error = ErrChanged.Error()
	}
	s.Pending = nil
	return j.save(*s)
}

// 清理锁只确认归属, 上传是否生效由下一轮同步重新读取并与 Upload 比较.
func (j Job) recoverPending(ctx context.Context, c settings, s *saved) error {
	if err := j.recoverLocal(ctx, s); err != nil || s.Owner == "" {
		return err
	}
	if err := j.cleanupWrite(ctx, c.Config, s); err != nil {
		return err
	}
	return j.save(*s)
}

// 面板启动时先恢复本地配置. 任务备份的网络重试留给后台调度器.
func (m *Manager) RecoverOnStart(ctx context.Context) error { return m.recover(ctx, true) }
func (m *Manager) Recover(ctx context.Context) error        { return m.recover(ctx, false) }

func (j Job) pendingBackup(s saved) bool {
	// 本地事务可能刚提交删除, 还没来得及启动异步上传.
	return j.resource == webdav.Tasks && (s.TaskRetry || s.Error == "" && j.tasks.PendingTaskDeletions() && j.Enabled())
}

func (m *Manager) recover(ctx context.Context, startup bool) error {
	if err := m.device.RecoverRuleSyncSchedule(ctx); err != nil {
		return err
	}
	c, err := m.load()
	if err != nil || c.Config.Address == "" {
		return err
	}
	var result error
	for _, j := range m.jobs() {
		if s, err := j.state(c); err != nil {
			result = errors.Join(result, err)
		} else if s.Pending != nil || s.Owner != "" || j.pendingBackup(s) {
			if j.resource == webdav.Tasks && startup {
				result = errors.Join(result, ErrBusy)
				continue
			}
			result = errors.Join(result, j.recover(ctx))
		}
	}
	return result
}

func (j Job) recover(ctx context.Context) error {
	release, err := j.lock()
	if err != nil {
		return err
	}
	defer release()
	return j.recoverLocked(ctx)
}

func (j Job) recoverLocked(ctx context.Context) error {
	c, err := j.load()
	if err != nil {
		return err
	}
	s, err := j.state(c)
	if err != nil {
		return err
	}
	if j.pendingBackup(s) {
		on, err := j.enabled()
		if err != nil {
			return err
		}
		if on {
			// 和 cron 及手动重试共用进程锁与单向合并, 总是读取最新任务和待删除记录.
			return j.run(ctx, Command{})
		}
		s.TaskRetry = false
		if err := j.save(s); err != nil {
			return err
		}
	}
	return j.recoverPending(ctx, c, &s)
}
