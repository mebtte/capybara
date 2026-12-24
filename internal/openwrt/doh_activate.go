package openwrt

import (
	"context"
	"errors"
	"maps"
	"net"
	"os"
	"reflect"
	"slices"
	"strconv"
	"time"

	"capybara/internal/doh"
)

// 切换前与回滚前都重新检查现场. 未知的第三份配置留给管理员, 避免覆盖其它写入.
func (c *Client) checkDoHImage(ctx context.Context, from, to dohImage) (dohUpstream, error) {
	for name, body := range to.Files {
		actual, err := c.dohRead(name)
		if err != nil || actual != body && actual != from.Files[name] {
			return dohUpstream{}, doh.ErrConflict
		}
	}
	current, err := c.dohDNS(ctx, struct{}{})
	if err != nil {
		return current, err
	}
	if !reflect.DeepEqual(current, from.DNS) && !reflect.DeepEqual(current, to.DNS) {
		return current, doh.ErrConflict
	}
	return current, nil
}

func (c *Client) activateDoH(ctx context.Context, from, to dohImage, rollback bool) error {
	current, err := c.checkDoHImage(ctx, from, to)
	if err != nil {
		return err
	}
	s, err := to.settings()
	if err != nil {
		return err
	}
	// 停用时先恢复原上游并确认 dnsmasq 已重载, 再关闭本地代理.
	if !s.Enabled && (from.DNS.ServersFile == dohServers || current.ServersFile == dohServers) {
		if err := c.switchDoHDNS(ctx, current, to.DNS, false); err != nil {
			return err
		}
	}
	if !to.Running {
		// 升级后初始化脚本可能缺失. 补齐受管入口再撤销残留的开机链接和运行实例.
		_, entryErr := os.Stat(c.dohPath(dohService))
		if to.Files[dohService] != "" && (from.Files[dohService] == "" || os.IsNotExist(entryErr)) {
			if err := c.dohPublish(dohService, from.Files[dohService], to.Files[dohService]); err != nil {
				return err
			}
		}
		if err := c.stopDoH(ctx, to.Boot); err != nil {
			return err
		}
	}
	// 旧脚本把所有上游视作直连. 升级时先发布能识别出口的脚本,
	// 回滚到旧版时先恢复原配置, 确保中途断电也能按预期选路.
	files := slices.Sorted(maps.Keys(dohAssets()))
	if len(dohTargets(s.Providers)) > 0 {
		files = append(files, dohFile)
	} else {
		files = append([]string{dohFile}, files...)
	}
	for _, name := range files {
		if err := c.dohPublish(name, from.Files[name], to.Files[name]); err != nil {
			return err
		}
	}
	previous, _ := from.settings()
	// 故障期间仍允许用户选择严格加密或允许回退. 这些变更继续由同一批上游的健康检查确认.
	policyOnly := previous.Enabled && sameDoHResolvers(previous.Config, s.Config) && previous.Fallback != s.Fallback
	if to.Running {
		var used []doh.Provider
		if from.Running && previous.Enabled {
			used = previous.Providers
		}
		if !rollback && !dohPortsFree(used, s.Providers) {
			return doh.ErrStart
		}
		if err := c.startDoH(ctx, to.Boot, s, rollback, policyOnly); err != nil {
			return err
		}
	}
	// 启用时先验证实际代理进程的查询结果. 回滚允许原上游离线, 由常驻服务接管故障处理.
	if s.Enabled {
		if err := c.switchDoHDNS(ctx, current, to.DNS, !rollback && to.Running && !policyOnly); err != nil {
			return err
		}
	}
	if _, err := c.checkDoHImage(ctx, to, to); err != nil {
		return err
	}
	return nil
}

func (c *Client) stopDoH(ctx context.Context, boot bool) error {
	if _, err := os.Lstat(c.dohPath(dohService)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if c.dohRun(ctx, dohService, "running") == nil {
		if c.dohRun(ctx, dohService, "stop") != nil {
			return doh.ErrStart
		}
		// procd 异步停止所有实例. 等待正在处理查询的代理退出后再清理开机链接.
		wait, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		for c.dohRun(wait, dohService, "running") == nil {
			select {
			case <-wait.Done():
				return doh.ErrStart
			case <-time.After(150 * time.Millisecond):
			}
		}
		if wait.Err() != nil {
			return doh.ErrStart
		}
	}
	return c.dohBoot(ctx, boot)
}

func (c *Client) dohBoot(ctx context.Context, enabled bool) error {
	count, err := c.dohLinks()
	if err != nil {
		return err
	}
	expected := 0
	if enabled {
		expected = 2
	}
	if count == expected && (c.dohRun(ctx, dohService, "enabled") == nil) == enabled {
		return nil
	}
	action := "disable"
	if enabled {
		action = "enable"
	}
	if c.dohRun(ctx, dohService, action) != nil || (c.dohRun(ctx, dohService, "enabled") == nil) != enabled {
		return doh.ErrStart
	}
	if n, err := c.dohLinks(); err != nil || n != expected || syncConfigDir(c.dohPath("/etc/rc.d")) != nil {
		return doh.ErrStart
	}
	return nil
}

func (c *Client) startDoH(ctx context.Context, boot bool, settings dohSettings, rollback, policyOnly bool) error {
	if err := c.dohBoot(ctx, boot); err != nil {
		return err
	}
	if c.dohRun(ctx, dohService, "restart") != nil {
		return doh.ErrStart
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		if c.dohRun(ctx, dohService, "running") == nil {
			if rollback {
				return nil
			}
			if health, err := c.readDoHHealth(settings); err == nil && health.State == "running" {
				if policyOnly || availableDoH(health.Results) {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return doh.ErrProbe
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (c *Client) switchDoHDNS(ctx context.Context, before, next dohUpstream, verify bool) error {
	if err := c.changeDoHDNS(ctx, before, next); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if c.reloadDNSMasq(ctx) != nil {
		return doh.ErrStart
	}
	if verify {
		if c.dohVerify != nil {
			return c.dohVerify(ctx)
		}
		if err := c.inspectDoHDNS(next, true); err != nil {
			return err
		}
		for !localDoHQuery(ctx, "127.0.0.1:53") {
			select {
			case <-ctx.Done():
				return doh.ErrProbe
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	return nil
}

func dohPortsFree(used, next []doh.Provider) bool {
	for i, provider := range next {
		if provider.Target != "" || i < len(used) && used[i].Target == "" {
			continue
		}
		addr := "127.0.0.1:" + strconv.Itoa(19553+i)
		udp, err := net.ListenPacket("udp4", addr)
		if err != nil {
			return false
		}
		udp.Close()
		tcp, err := net.Listen("tcp4", addr)
		if err != nil {
			return false
		}
		tcp.Close()
	}
	return true
}
