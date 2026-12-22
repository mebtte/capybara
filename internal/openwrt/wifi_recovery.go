package openwrt

import (
	"context"
	"errors"
	"os"

	"capybara/internal/diagnostics"
)

func (c *Client) beginWiFiJournal(ctx context.Context, j wifiJournal) error {
	if err := c.saveWiFiJournal(j); err != nil {
		if errors.Is(err, os.ErrExist) && j.Reload != nil {
			// 同一范围的旧操作先核对运行状态, 让当前编辑重新确认.
			names := []string{j.Name}
			return c.recoverBeforeWiFiWrite(ctx, names, names)
		}
		// 写入异常可能发生在记录已发布、目录尚待同步时. 后台重新检查实际文件.
		c.noteWiFiRecovery(WiFiRetry)
		if errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrInvalid) {
			diagnostics.Warn(ctx, "wifi.journal", "failed", diagnostics.Reason("conflict"))
			return ErrWiFiConflict
		}
		diagnostics.Error(ctx, "wifi.journal", "failed", diagnostics.Reason("wifi_storage"))
		return errUnavailable
	}
	delete(c.wifiCleanup, j.Name)
	return nil
}

func (c *Client) finishWiFiJournal(ctx context.Context, j *wifiJournal) WiFiRecovery {
	if j == nil {
		return WiFiRecovered
	}
	// 同一进程内已确认生效的配置只再尝试清理. 每次删除前仍逐项核对原记录.
	_, retrying := c.wifiCleanup[j.Name]
	if err := c.clearWiFiJournal(*j); err != nil {
		if c.wifiCleanup == nil {
			c.wifiCleanup = make(map[string]wifiJournal)
		}
		c.wifiCleanup[j.Name] = *j
		state := journalFailure(err)
		c.noteWiFiRecovery(state)
		if state == WiFiBlocked {
			diagnostics.Warn(ctx, "wifi.journal", "failed", diagnostics.Reason("conflict"))
		} else if !retrying {
			diagnostics.Warn(ctx, "wifi.journal", "retry", diagnostics.Reason("wifi_storage"))
		}
		return state
	}
	if retrying {
		delete(c.wifiCleanup, j.Name)
		diagnostics.Info(ctx, "wifi.journal", "recovered")
	}
	return WiFiRecovered
}

// 调用方持有无线写锁. DHCP 写锁覆盖从核对 UCI 到重载的全过程.
func (c *Client) recoverWiFiNetworks(ctx context.Context, pending []wifiJournal) WiFiRecovery {
	unlock, err := c.lockDeviceDHCP(ctx)
	if err != nil {
		return WiFiRetry
	}
	defer unlock()

	// 也覆盖仅服务进程退出的情况. 先确保当前无线引用已经落盘, 再清理其余配置.
	if c.syncWiFiConfig("wireless") != nil {
		diagnostics.Error(ctx, "wifi.recover", "retry", diagnostics.Reason("wifi_storage"))
		return WiFiRetry
	}
	type resolved struct {
		journal  wifiJournal
		retained bool
	}
	var ready []resolved
	state := WiFiRecovered
	for _, j := range pending {
		if ctx.Err() != nil {
			return WiFiRetry
		}
		var reply struct{ State string }
		err := c.runUCIScript(ctx, wifiReconcileCode, j, &reply)
		switch {
		case err != nil:
			diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason(stepReason(ctx, err)))
			state = WiFiRetry
		case reply.State == "removed" || reply.State == "retained":
			ready = append(ready, resolved{j, reply.State == "retained"})
		case reply.State == "conflict":
			diagnostics.Warn(ctx, "wifi.recover", "failed", diagnostics.Reason("conflict"))
			state = max(state, WiFiBlocked)
		default:
			diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason("response"))
			state = WiFiRetry
		}
	}
	if len(ready) == 0 {
		return state
	}
	// 进程可能在上一次提交和重载之间退出. 即使 UCI 已一致, 仍需要让运行状态跟上.
	if err := c.syncWiFiConfig("network", "dhcp", "firewall"); err != nil {
		diagnostics.Error(ctx, "wifi.recover", "retry", diagnostics.Reason("wifi_storage"))
		return WiFiRetry
	}
	if err := c.reloadZone(ctx, true); err != nil {
		diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason("command"))
		return WiFiRetry
	}
	// 重载无线前核对限速和已安装的管理规则, 已删除的网段也要确认限速已清除.
	for _, item := range ready {
		j := item.journal
		var after *wifiZone
		if item.retained {
			after = &j.Zone
		}
		if c.checkWiFiLimit(ctx, j.Name, &j.Zone, after) != nil ||
			c.accessReady && (c.checkManagement(ctx, j.Name, item.retained && j.Zone.Admin) != nil ||
				item.retained && c.checkZone(ctx, j.Name, j.Zone) != nil) {
			diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason("management"))
			return WiFiRetry
		}
	}
	if c.reloadWiFi(ctx) != nil {
		diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason("command"))
		return WiFiRetry
	}
	for _, item := range ready {
		action := "wifi.cleanup"
		if item.retained {
			action = "wifi.retain"
		}
		diagnostics.Info(ctx, action, "success")
		state = max(state, c.finishWiFiJournal(ctx, &item.journal))
	}
	return state
}
