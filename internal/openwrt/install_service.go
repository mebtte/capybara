package openwrt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// rc.common 的 enabled 只检查链接类型. enable 会重建两个链接, 先核对它们的目标.
var bootNames = []string{"S95capybara", "K10capybara"}

func (i serviceInstaller) bootLinks() (int, error) {
	count := 0
	for _, name := range bootNames {
		path := filepath.Join(i.root, "/etc/rc.d", name)
		link, err := os.Readlink(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || link != "../init.d/capybara" && link != "/etc/init.d/capybara" {
			if err == nil {
				err = fmt.Errorf("请核对开机和关机链接 %s", path)
			}
			return 0, installCheck("migration_boot", filepath.Join("/etc/rc.d", name), err)
		}
		count++
	}
	return count, nil
}

func (i serviceInstaller) activate(ctx context.Context, program, script serviceFile) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	command := func(action string) error {
		if err := program.check(); err != nil {
			return err
		}
		if err := script.check(); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, script.entry, action)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		if err := i.run(cmd); err != nil {
			return fmt.Errorf("%s %s: %w", script.entry, action, err)
		}
		return nil
	}
	running, err := serviceStatus(command("running"))
	if err != nil {
		return err
	}
	enabled, err := serviceStatus(command("enabled"))
	if err != nil {
		return err
	}
	if !running {
		if err := command("start"); err != nil {
			return err
		}
	}
	if !running || !enabled {
		// procd 异步启动. 处理中断后残留的实例时也要检查进程是否提前退出.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(i.settle):
		}
		if err := command("running"); err != nil {
			return err
		}
	}
	if !enabled {
		if _, err := i.bootLinks(); err != nil {
			return err
		}
		if err := command("enable"); err != nil {
			return err
		}
		if err := command("enabled"); err != nil {
			return err
		}
	}
	if count, err := i.bootLinks(); err != nil {
		return err
	} else if count != len(bootNames) {
		return errors.New("请检查卡皮巴拉的开机和关机链接")
	}
	if err := syncConfigDir(filepath.Join(i.root, "/etc/rc.d")); err != nil {
		return err
	}
	return command("running")
}
