package rulesync

import (
	"context"
	"errors"

	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

var (
	errUnconfigured = errors.New("请先在\"同步与备份\"中配置 WebDAV")
	ErrInvalid      = errors.New("请检查同步操作和冲突选择")
	ErrPlan         = errors.New("请检查同步或备份的周期, 时间和星期")
)

type Status struct {
	ConnectionRevision string           `json:"connectionRevision"`
	DeleteRevision     string           `json:"deleteRevision,omitempty"`
	Revision           string           `json:"revision"`
	Configured         bool             `json:"configured"`
	Enabled            bool             `json:"enabled"`
	Running            bool             `json:"running"`
	Cron               string           `json:"cron,omitempty"`
	Plan               openwrt.SyncPlan `json:"plan"`
	Timezone           string           `json:"timezone,omitempty"`
	LastAt             int64            `json:"lastAt"`
	NextAt             int64            `json:"nextAt"`
	Error              string           `json:"error,omitempty"`
	Missing            bool             `json:"missing,omitempty"`
	Conflicts          []Conflict       `json:"conflicts,omitempty"`
	cleanup            bool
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
	s := Status{
		ConnectionRevision: c.Revision,
		Configured:         c.Config.Address != "", Enabled: cron.Enabled, Cron: cron.Cron,
		Plan: cron.Plan, Timezone: cron.Timezone, NextAt: cron.NextAt, LastAt: state.LastAt,
		Error: state.Error, Missing: state.Missing != "",
	}
	s.cleanup = state.Owner != "" || j.resource == webdav.Tasks && state.TaskRetry
	s.Revision = openwrt.Revision([]any{c.Revision, j.Resource(), cron.Revision, state.Missing, state.Conflict})
	// 仅手动模式也需要处理冲突. 本机任务删除仍只在自动备份开启时关联远端.
	if s.Enabled && j.resource == webdav.Tasks {
		s.DeleteRevision = taskDeleteRevision(c)
	}
	if state.Conflict != nil {
		s.Conflicts = state.Conflict.Conflicts
	}
	return s, cron.Revision, nil
}

// Start 先在锁内校验页面版本并提交计划. 有网络操作时, 后台任务接手锁直到结果落盘.
func (j Job) Start(ctx context.Context, cmd Command) (func(context.Context) error, error) {
	if (cmd.Action == "schedule") != (cmd.Plan != nil) || cmd.Plan != nil && !cmd.Plan.Valid() {
		return nil, ErrPlan
	}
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
	if err == nil && s.Cron == "pending" {
		if err := j.device.RecoverRuleSyncSchedule(ctx); err != nil {
			return nil, errors.Join(openwrt.ErrRuleSyncPending, err)
		}
		s, expected, err = j.inspect(ctx)
	}
	if err != nil {
		return nil, err
	}
	if s.Revision != cmd.Revision {
		return nil, ErrChanged
	}
	if !s.Configured && cmd.Action != "disable" {
		return nil, errUnconfigured
	}
	if j.resource == webdav.Tasks && (cmd.Action == "restore" || cmd.Action == "resolve") {
		return nil, ErrInvalid
	}
	if (cmd.Action == "resolve") != (len(cmd.Choices) > 0) {
		return nil, ErrInvalid
	}
	switch cmd.Action {
	case "schedule":
		// 编辑周期只修改计划. 首次开启和本地保存各自触发即时执行.
		if s.Cron == "conflict" {
			return nil, openwrt.ErrCronConflict
		}
		if *cmd.Plan == s.Plan {
			return nil, nil
		}
		return nil, j.setSchedule(ctx, s.Enabled, *cmd.Plan, expected)
	case "enable", "disable", "repair":
		on := cmd.Action != "disable"
		if cmd.Action == "enable" && s.Enabled || cmd.Action != "enable" && !s.Enabled {
			return nil, ErrChanged
		}
		err = j.setSchedule(ctx, on, s.Plan, expected)
		if err != nil || (!on && !s.cleanup) {
			return nil, err
		}
	case "resolve", "sync", "restore":
		if cmd.Action == "restore" && !s.Missing {
			return nil, ErrChanged
		}
		cmd.manualOnly = !s.Enabled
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
