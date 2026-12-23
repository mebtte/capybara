package openwrt

import "context"

func (c *Client) SubscriptionSyncEnabled() (bool, error) { return c.syncEnabled(feedsCommand) }
func (c *Client) SubscriptionSyncSchedule(ctx context.Context) (RuleSyncSchedule, error) {
	return c.syncSchedule(ctx, feedsCommand)
}
func (c *Client) SetSubscriptionSyncSchedule(ctx context.Context, on bool, revision string) error {
	return c.setSyncSchedule(ctx, feedsCommand, on, revision)
}

// 一个整点入口处理所有启用的订阅, 具体周期由各订阅的上次成功时间决定.
func (c *Client) SetDNSUpdates(ctx context.Context, on bool) error {
	if err := c.RecoverRuleSyncSchedule(ctx); err != nil {
		return err
	}
	s, err := c.syncSchedule(ctx, updateDNSCommand)
	if err != nil {
		return err
	}
	if s.Cron == "conflict" {
		return ErrCronConflict
	}
	if s.Enabled == on && (!on || s.Cron == "") {
		return nil
	}
	return c.setSyncSchedule(ctx, updateDNSCommand, on, s.Revision)
}
