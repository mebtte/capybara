package openwrt

import (
	"context"
	"errors"

	"capybara/internal/store"
)

var (
	ErrRebootPlanChanged = errors.New("openwrt: reboot plan changed")
	ErrCronConflict      = errors.New("openwrt: conflicting cron schedule")
	ErrCronMissing       = errors.New("openwrt: cron service unavailable")
	ErrCronStopped       = errors.New("openwrt: cron inactive or autostart disabled")
	ErrCronRollback      = errors.New("openwrt: failed to restore cron schedule")
	cronWrites           = make(chan struct{}, 1)
)

type cronManager struct {
	client *Client
	path   string
}

func (c *Client) RebootPlan(ctx context.Context) (store.RebootPlan, error) {
	return (cronManager{c, RootCrontabPath}).read(ctx)
}

func (c *Client) SetRebootPlan(ctx context.Context, expected, next store.RebootPlan) error {
	return (cronManager{c, RootCrontabPath}).edit(ctx, expected, next)
}

// 改变系统时区后, 已运行的 crond 需要重新读取本地时间规则.
func (c *Client) ReloadCronTimezone(ctx context.Context) error {
	return (cronManager{c, c.timezoneCronPath}).reloadTimezone(ctx)
}

func lockCron(ctx context.Context) (func(), error) {
	select {
	case cronWrites <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-cronWrites
			return nil, err
		}
		return func() { <-cronWrites }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m cronManager) load() (cronFile, cronSection, error) {
	file, err := readCronFile(m.path)
	if err != nil {
		return cronFile{}, cronSection{}, err
	}
	section, err := parseCron(file.body)
	return file, section, err
}

func (m cronManager) read(ctx context.Context) (store.RebootPlan, error) {
	unlock, err := lockCron(ctx)
	if err != nil {
		return store.RebootPlan{}, err
	}
	defer unlock()
	_, section, err := m.load()
	if err != nil || !section.plan.Enabled {
		return section.plan, err
	}
	// 故障时仍返回已保存计划, 供界面显示和重新启用.
	state, err := m.state(ctx, rebootDependencies...)
	if err == nil && (!state.enabled || !state.running) {
		err = ErrCronStopped
	}
	return section.plan, err
}

func (m cronManager) edit(ctx context.Context, expected, next store.RebootPlan) error {
	if !expected.Valid() || !next.Valid() {
		return ErrCronConflict
	}
	unlock, err := lockCron(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	old, section, err := m.load()
	if err != nil {
		return err
	}
	// 在写锁内只比较受管计划. 已达到目标的重试保留原文件格式, 继续核对 cron 状态.
	if !section.plan.Equal(expected) && !section.plan.Equal(next) {
		return ErrRebootPlanChanged
	}
	err = m.writePlan(ctx, old, section, next)
	if errors.Is(err, ErrCronConflict) {
		// SSH 可能在读取和原子替换之间改写文件. 只把可解析的新计划识别为表单过期.
		if _, current, checkErr := m.load(); checkErr == nil && !current.plan.Equal(expected) {
			return ErrRebootPlanChanged
		}
	}
	return err
}

func (m cronManager) writePlan(ctx context.Context, old cronFile, section cronSection, p store.RebootPlan) error {
	next := old
	if !section.plan.Equal(p) {
		next = cronFile{exists: true, body: section.replace(old.body, p)}
	}
	if !section.plan.Enabled && !p.Enabled {
		// 注释中的计划仅涉及文件, 让管理员决定其它 cron 任务的运行状态.
		if old == next {
			return nil
		}
		return replaceCronFile(m.path, old, next)
	}
	var dependencies []string
	if p.Enabled {
		dependencies = rebootDependencies
	}
	state, err := m.state(ctx, dependencies...)
	if err != nil && (!errors.Is(err, ErrCronMissing) || p.Enabled) {
		return err
	}
	return m.commit(ctx, old, next, state, p.Enabled)
}

// 受管任务共用同一把写锁. 从替换任务表到服务核验和回滚全程持锁.
func (m cronManager) commit(ctx context.Context, old, next cronFile, state cronState, enable bool) error {
	return m.commitReload(ctx, old, next, state, enable, false)
}

// 中断后任务表可能已经写入, 此时仅需按当前服务状态补做重载.
func (m cronManager) commitReload(ctx context.Context, old, next cronFile, state cronState, enable, pending bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 文件替换后, 即使客户端断线也要完成服务核验或回滚.
	ctx = context.WithoutCancel(ctx)
	if old != next {
		if err := replaceCronFile(m.path, old, next); err != nil {
			return err
		}
	}
	if err := m.apply(ctx, state, enable, old != next || pending); err != nil {
		if old != next && replaceCronFile(m.path, next, old) != nil {
			return ErrCronRollback
		}
		if !m.restore(ctx, state, old != next) {
			return ErrCronRollback
		}
		return err
	}
	return nil
}
