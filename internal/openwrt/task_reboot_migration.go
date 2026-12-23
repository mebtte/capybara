package openwrt

import (
	"context"

	"capybara/internal/tasks"
)

// 每台设备原有一个受管重启计划. 用固定 ID 识别重新导入的旧段, 也让恢复流程识别首次迁移.
var rebootMigrationID = Revision(cronBegin)

// 迁移只重载运行中的 cron. 后续编辑或修复仍按用户选择启动并设置自启.
func (r taskRecord) enableCron(t tasks.Task) bool {
	return scheduledTask(t) && (r.ID != rebootMigrationID || r.Before != "")
}

// MigrateReboot 在原位置用通用任务段替换完整匹配的旧计划.
// 新任务版本的发布与旧命令的移除归于同一次原子替换, 中断后沿用任务事务恢复.
func (m *TaskManager) MigrateReboot(ctx context.Context) error {
	// 已发布的任务由通用恢复入口接手. 仅在发现旧段时进入写锁, 锁内再按最新值核对.
	if _, section, err := m.load(); err != nil || !section.present() {
		return err
	}
	return m.editTasks(ctx, func(h tasks.History, old cronFile) error {
		section, err := parseCron(old.body)
		if err != nil || !section.present() {
			return err
		}
		e, err := currentTask(h.Dir, old.body, rebootMigrationID)
		if err != nil {
			return err
		}
		if e.ID != "" {
			return ErrCronConflict
		}
		p := section.plan
		plan := tasks.Plan{Kind: "daily", Enabled: p.Enabled, Cron: rebootExpression(p)}
		if len(p.Days) != 7 {
			plan.Kind = "week"
		}
		next := tasks.Task{ID: rebootMigrationID, Definition: tasks.Definition{
			Name: "重启路由器", Action: tasks.ActionReboot, Plans: []tasks.Plan{plan},
		}}
		if err := next.Validate(); err != nil {
			return ErrCronConflict
		}
		body, rev := taskScript(next.Definition)
		next.Revision = rev
		e.ID, e.start, e.end = next.ID, section.start, section.end
		return m.commitTask(ctx, h, old, e, next, body, TaskChange{})
	})
}
