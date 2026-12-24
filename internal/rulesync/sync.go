package rulesync

import (
	"context"
	"errors"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

type Command struct {
	Action     string
	Revision   string
	Choices    map[string]string
	Plan       *openwrt.SyncPlan
	manualOnly bool
}

// 自动任务与用户操作共用进程锁. 取得锁后再次核对计划, 避免执行已经关闭的计划.
func (j Job) Auto(ctx context.Context) error {
	release, err := j.lock()
	if err != nil {
		return err
	}
	defer release()
	on, err := j.enabled()
	if err != nil || !on {
		return err
	}
	return j.run(ctx, Command{})
}

func (j Job) run(ctx context.Context, cmd Command) error {
	c, err := j.load()
	if err != nil {
		return err
	}
	s, err := j.state(c)
	if err != nil {
		return err
	}
	err = j.sync(ctx, c, &s, cmd)
	if j.resource == webdav.Tasks {
		s.TaskRetry = !cmd.manualOnly && (webdav.Retryable(err) || s.Owner != "" || errors.Is(err, ErrStorage))
	}
	s.Error = ""
	if err != nil {
		s.Error = err.Error()
	}
	if saveErr := j.save(s); saveErr != nil {
		return saveErr
	}
	return err
}

func (j Job) sync(ctx context.Context, c settings, s *saved, cmd Command) error {
	if c.Config.Address == "" {
		return errUnconfigured
	}
	if err := j.recoverPending(ctx, c, s); err != nil {
		return err
	}
	// 每次连接配置变更后重新实测并发保护, 定时任务和手动同步沿用同一方式.
	if s.Verified != c.Revision {
		method, err := c.Config.Probe(ctx)
		if err != nil {
			return err
		}
		s.Verified, s.LockMethod = c.Revision, method
	}
	if j.resource == webdav.Tasks {
		return j.backupTasks(ctx, c, s, !cmd.manualOnly)
	}
	for range 4 {
		data, etag, err := j.readRemote(ctx, c.Config, s.LockMethod != "")
		missing := errors.Is(err, webdav.ErrMissing)
		if err != nil && !missing {
			return err
		}
		var remote []item
		if !missing {
			remote, err = j.decode(data)
			if err != nil {
				return err
			}
		}
		local, revision, err := j.local(ctx, s)
		if err != nil {
			return err
		}
		next, err := j.compare(s, cmd, local, revision, remote, etag)
		if err != nil || next == nil {
			return err
		}
		if !j.equalRules(local, next) {
			// 本机先走原有事务并核验. 断电后按两端实际内容决定合并基线.
			s.Pending = &pending{revision, next, remote}
			if err := j.save(*s); err != nil {
				return err
			}
			if err := j.apply(ctx, revision, next); err != nil {
				return err
			}
			s.Pending = nil
		}
		if missing || !j.equalRules(next, remote) {
			// 记录本次已纳入本机的远端版本. 条件写入失败后可在这个版本上重放本地差异.
			if !missing {
				s.Base = remote
			}
			current, _, err := j.local(ctx, s)
			if err != nil {
				return err
			}
			if !j.equalRules(current, next) {
				if cmd.Action == "resolve" || cmd.Action == "restore" {
					return ErrChanged
				}
				continue
			}
			err = j.upload(ctx, c.Config, s, next, etag)
			if errors.Is(err, webdav.ErrChanged) {
				s.Upload = nil
				// 锁清理成功后才能为下一次写入分配新标识.
				if s.Owner != "" {
					return err
				}
				if cmd.Action == "resolve" || cmd.Action == "restore" {
					return ErrChanged
				}
				continue
			}
			if err != nil {
				return err
			}
		}
		s.Upload = nil
		s.Review = false
		s.Base = next
		s.LastAt = time.Now().Unix()
		return nil
	}
	return webdav.ErrChanged
}

// compare 每轮都使用新读到的两端数据. nil 结果表示本轮等待用户核对.
func (j Job) compare(s *saved, cmd Command, local []item, revision string, remote []item, etag string) ([]item, error) {
	if local == nil {
		if len(s.Base) > 0 || len(s.Upload) > 0 {
			if j.resource == webdav.Subscriptions {
				return nil, errors.New("本机域名订阅配置文件缺失, 请恢复后同步")
			}
			return nil, errors.New("本机代理配置文件缺失, 请恢复后同步")
		}
		local = []item{}
	}
	// 已同步过的文件突然消失时保留本地. 明确提交空数组和删除文件有不同含义.
	if remote == nil {
		if s.Base != nil || s.Missing != "" || s.Conflict != nil {
			if cmd.Action != "restore" || s.Missing != revision {
				s.Missing, s.Conflict = revision, nil
				if cmd.Action == "restore" || cmd.Action == "resolve" {
					return nil, ErrChanged
				}
				return nil, nil
			}
		}
		s.Missing = ""
		return local, nil
	}
	if s.Upload != nil {
		// 上次写入的响应丢失, 且远端又有修改时, 逐条确认才能避免回填已删除的记录.
		if j.equalRules(remote, s.Upload) {
			s.Base = s.Upload
		} else if !j.equalRules(remote, s.Base) {
			s.Review = true
		}
	}
	s.Upload = nil
	// 如果确认期间内容发生变化, 重新计算冲突供下一轮确认, 保留双方的最新修改.
	stale := cmd.Action == "restore" || cmd.Action == "resolve" && (s.Conflict == nil || s.Conflict.Local != revision || s.Conflict.ETag != etag)
	if stale {
		cmd.Choices = nil
	}
	merged, conflicts, err := j.merge(s.Base, local, remote, cmd.Choices, s.Review)
	if err != nil {
		return nil, err
	}
	s.Conflict, s.Missing = nil, ""
	if len(conflicts) > 0 {
		s.Conflict = &comparison{revision, etag, conflicts}
	}
	if stale {
		return nil, ErrChanged
	}
	return merged, nil
}
