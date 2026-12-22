package openwrt

import (
	"context"
	"errors"
	"time"

	"capybara/internal/rebootlock"
)

var dhcpWrites = make(chan struct{}, 1)

// 面板和 cron 独立进程都可能提交 dhcp. 按进程内队列、文件锁的固定顺序进入,
// 从读取原始配置到 DNS 重载和回滚结束共用同一把锁.
func (c *Client) lockDeviceDHCP(ctx context.Context) (func(), error) {
	select {
	case dhcpWrites <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for {
		if err := ctx.Err(); err != nil {
			<-dhcpWrites
			return nil, err
		}
		file, err := rebootlock.Exclusive(c.dhcpLockPath)
		if err == nil {
			return func() {
				file.Close()
				<-dhcpWrites
			}, nil
		}
		if !errors.Is(err, rebootlock.ErrBusy) {
			<-dhcpWrites
			return nil, errUnavailable
		}
		select {
		case <-ctx.Done():
		case <-time.After(25 * time.Millisecond):
		}
	}
}
