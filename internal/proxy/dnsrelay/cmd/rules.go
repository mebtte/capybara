package main

import (
	"context"
	"errors"
	"time"

	"capybara/internal/rebootlock"
)

// procd 的 stop 返回时上一实例可能还在退出. 新实例与停用清理等待旧进程
// 完成最后一次 nft 提交, 避免跨版本误删新表或提前撤销转发.
func withServiceLock(ctx context.Context, run func(context.Context) error) error {
	wait, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	for {
		lock, err := rebootlock.Exclusive("/var/run/capybara-dns.lock")
		if err == nil {
			defer lock.Close()
			return run(ctx)
		}
		if !errors.Is(err, rebootlock.ErrBusy) {
			return err
		}
		select {
		case <-wait.Done():
			return wait.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
