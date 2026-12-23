package openwrt

import "context"

// 独立备份进程每次从 root 任务表读取实际开关, 停用后残留的触发也会重新核对.
func (c *Client) TaskBackupEnabled() (bool, error) {
	return c.syncEnabled(backupTasksCommand)
}

func (c *Client) TaskBackupSchedule(ctx context.Context) (RuleSyncSchedule, error) {
	return c.syncSchedule(ctx, backupTasksCommand)
}

func (c *Client) SetTaskBackupSchedule(ctx context.Context, on bool, revision string) error {
	return c.setSyncSchedule(ctx, backupTasksCommand, on, revision)
}
