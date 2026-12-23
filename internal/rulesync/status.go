package rulesync

import (
	"context"
	"errors"

	"capybara/internal/openwrt"
)

var (
	errUnconfigured = errors.New("请先在设置页配置 WebDAV")
	ErrInvalid      = errors.New("请检查同步操作和冲突选择")
)

type Status struct {
	DeleteRevision string     `json:"deleteRevision,omitempty"`
	Revision       string     `json:"revision"`
	Configured     bool       `json:"configured"`
	Enabled        bool       `json:"enabled"`
	Running        bool       `json:"running"`
	Cron           string     `json:"cron,omitempty"`
	LastAt         int64      `json:"lastAt"`
	NextAt         int64      `json:"nextAt"`
	Error          string     `json:"error,omitempty"`
	Missing        bool       `json:"missing,omitempty"`
	Conflicts      []Conflict `json:"conflicts,omitempty"`
	cleanup        bool
}

func (j Job) Status(ctx context.Context) (Status, error) {
	running := j.running()
	s, _, err := j.inspect(ctx)
	s.Running = running || j.running()
	return s, err
}

func (j Job) inspect(ctx context.Context) (Status, string, error) {
	c, err := j.load()
	if err != nil {
		return Status{}, "", err
	}
	state, err := j.state(c)
	if err != nil {
		return Status{}, "", err
	}
	cron, err := j.schedule(ctx)
	if err != nil {
		return Status{}, "", err
	}
	s := Status{Configured: c.Config.Address != "", Enabled: cron.Enabled, Cron: cron.Cron, NextAt: cron.NextAt, LastAt: state.LastAt}
	s.cleanup = state.Owner != "" || j.backup && state.TaskRetry
	s.Revision = openwrt.Revision([]any{c.Revision, j.Resource(), cron.Revision, state.Missing, state.Conflict})
	if s.Enabled {
		if j.backup {
			s.DeleteRevision = taskDeleteRevision(c)
		}
		s.Error = state.Error
		s.Missing = state.Missing != ""
		if state.Conflict != nil {
			s.Conflicts = state.Conflict.Conflicts
		}
	}
	return s, cron.Revision, nil
}

// Start 先在锁内校验页面版本并提交计划. 有网络操作时, 后台任务接手锁直到结果落盘.
func (j Job) Start(ctx context.Context, cmd Command) (func(context.Context) error, error) {
	release, err := j.lock()
	if err != nil {
		return nil, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	s, expected, err := j.inspect(ctx)
	if err != nil {
		return nil, err
	}
	if s.Revision != cmd.Revision {
		return nil, ErrChanged
	}
	if !s.Configured && cmd.Action != "disable" {
		return nil, errUnconfigured
	}
	if j.backup && (cmd.Action == "restore" || cmd.Action == "resolve") {
		return nil, ErrInvalid
	}
	if (cmd.Action == "resolve") != (len(cmd.Choices) > 0) {
		return nil, ErrInvalid
	}
	switch cmd.Action {
	case "enable", "disable", "repair":
		on := cmd.Action != "disable"
		if cmd.Action == "enable" && s.Enabled || cmd.Action != "enable" && !s.Enabled {
			return nil, ErrChanged
		}
		err = j.setSchedule(ctx, on, expected)
		if err != nil || (!on && !s.cleanup) {
			return nil, err
		}
	case "resolve", "sync", "restore":
		if !s.Enabled || cmd.Action == "restore" && !s.Missing {
			return nil, ErrChanged
		}
		if cmd.Action == "resolve" {
			if len(s.Conflicts) != len(cmd.Choices) {
				return nil, ErrChanged
			}
			for _, c := range s.Conflicts {
				if v := cmd.Choices[c.ID]; v != "local" && v != "remote" {
					return nil, ErrInvalid
				}
			}
		}
	default:
		return nil, ErrInvalid
	}
	handedOff = true
	return func(ctx context.Context) error {
		defer release()
		// 先停用定时任务, 断网时仅将旧锁的清理交给共用恢复调度器.
		if cmd.Action == "disable" {
			return j.recoverLocked(ctx)
		}
		return j.run(ctx, cmd)
	}, nil
}

func (j Job) Enabled() bool {
	enabled, err := j.enabled()
	return err == nil && enabled
}
