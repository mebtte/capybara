package openwrt

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	LimitHookPath = "/etc/hotplug.d/iface/95-capybara-limits"
	LimitKeepPath = "/lib/upgrade/keep.d/capybara-limits"
	limitKeep     = LimitHookPath + "\n" + LimitKeepPath + "\n"
	limitLock     = "/var/run/capybara-limits.lock"
)

//go:embed limits/rules.uc
var limitBuilder string

//go:embed limits/apply.uc
var limitApply string

// fw4 的 script include 和接口 hotplug 共同加载此文件. 仅使用系统已有命令.
// 子 shell 将锁和脚本的退出状态限制在本次调用内, 保留 hotplug 后续任务.
var limitHook = `#!/bin/sh
# capybara-limits-v1
(
    /usr/bin/ucode - <<'CAPYBARA_LIMITS'
let lockPath = "` + limitLock + `", lockFS = require("fs");
let entry = lockFS.lstat(lockPath);
if (entry && entry.type !== "file") exit(1);
let lock = lockFS.open(lockPath, "a", 384);
if (!lock || !lock.lock("x")) exit(1);
` + limitsCursor + limitDevicesCode + limitBuilder + limitApply + `
CAPYBARA_LIMITS
) || logger -t capybara-limits 'Failed to apply device limits'
`

func ValidLimitAsset(path string, content []byte) bool {
	return path == LimitHookPath && string(content) == limitHook ||
		path == LimitKeepPath && (string(content) == limitKeep || string(content) == hookKeep(limitKeep))
}

// 与 fw4 和热插拔共用文件锁, 避免旧的接口事件在保存后覆盖新规则.
func (c *Client) lockLimitEvents(ctx context.Context) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(c.limitRoot, limitLock), os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, ErrLimitUnavailable
	}
	info, statErr := f.Stat()
	if statErr != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, ErrLimitUnavailable
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, ErrLimitUnavailable
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func trustedLimitFile(path, name string) bool {
	h, err := hookFor(strings.TrimSuffix(path, name), name)
	if err != nil {
		return false
	}
	data, err := h.read()
	return err == nil && (name != LimitKeepPath || data == h.content(limitKeep))
}

func (c *Client) hasLimitHooks() bool {
	for _, name := range []string{LimitKeepPath, LimitHookPath} {
		if !trustedLimitFile(filepath.Join(c.limitRoot, name), name) {
			return false
		}
	}
	return true
}
