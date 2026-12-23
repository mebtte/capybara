package openwrt

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var wifiWrites = make(chan struct{}, 1)
var wifiManagedName = regexp.MustCompile(`^cbw[0-9a-f]{8}$`)

type wifiNetworkManager interface {
	prepareWiFiNetwork(context.Context, string, bool, *bool, *bool, *WiFiLimit, *WiFiAccessSnapshot) (wifiProvision, error)
	removeWiFiNetwork(context.Context, string, wifiZone) error
}

type wifiPower struct {
	WiFiRef
	Enabled bool `json:"enabled"`
}

type wifiChange struct {
	Block    *wifiBlock      `json:"block,omitempty"`
	Radio    *WiFiRadioInput `json:"radio,omitempty"`
	Edit     *wifiEdit       `json:"edit,omitempty"`
	Power    *wifiPower      `json:"power,omitempty"`
	Add      *WiFiInput      `json:"add,omitempty"`
	Delete   *WiFiRef        `json:"delete,omitempty"`
	Toggle   *WiFiRef        `json:"toggle,omitempty"`
	Bands    *WiFiRef        `json:"bands,omitempty"`
	Radios   []string        `json:"radios,omitempty"`
	Internet bool            `json:"internet"`
	LAN      *bool           `json:"lan,omitempty"`
	Admin    *bool           `json:"admin,omitempty"`
	Limit    *WiFiLimit      `json:"limit,omitempty"`
	Target   string          `json:"target,omitempty"`
	GroupTag string          `json:"groupTag,omitempty"`
	Expect   string          `json:"expect,omitempty"`
	Current  string          `json:"current,omitempty"`
	Check    bool            `json:"check"`
	Guarded  []string        `json:"guarded,omitempty"`

	// 仅在持锁准备网段时使用浏览器快照.
	expectedAccess *WiFiAccessSnapshot
}

type wifiResult struct {
	Initial  string    `json:"initial,omitempty"`
	Planned  string    `json:"planned,omitempty"`
	GroupTag string    `json:"groupTag,omitempty"`
	Zone     *wifiZone `json:"zone,omitempty"`
	State    string    `json:"state"`
	Before   string    `json:"before"`
	After    string    `json:"after"`
	Current  string    `json:"current,omitempty"`
	Internet bool      `json:"internet,omitempty"`
	LAN      bool      `json:"lan,omitempty"`
	Admin    bool      `json:"admin,omitempty"`
}

func (c *Client) WiFi(ctx context.Context) (WiFiConfig, error) {
	return c.readWiFi(ctx, false)
}

// WiFiTraffic 在持有无线写锁时也可读取, 以便在重载前保存旧接口的最后一次计数.
func (c *Client) WiFiTraffic(ctx context.Context) (WiFiConfig, error) {
	return c.readWiFi(ctx, true)
}

func (c *Client) readWiFi(ctx context.Context, trafficOnly bool) (WiFiConfig, error) {
	run, script := c.runWiFiScript, wifiReadCode
	if trafficOnly {
		run, script = c.runUCIScript, wifiTrafficReadCode
	}
	var cfg wifiSnapshot
	if err := run(ctx, script, nil, &cfg); err != nil {
		return WiFiConfig{}, err
	}
	if cfg.Radios == nil || cfg.Networks == nil {
		return WiFiConfig{}, errResponse
	}
	// 以正在运行的 fw4 为准. 同一轮只查询一次, 规则暂不可读时仍可管理 WiFi.
	checked, inherited := false, false
	for i := range cfg.Networks {
		n := &cfg.Networks[i]
		if !n.AdminInherited {
			continue
		}
		if !checked {
			rules, err := c.localCommand(ctx, "/usr/sbin/nft", "-n", "list", "chain", "inet", "fw4", "capybara_access")
			inherited = err == nil && strings.Contains(rules, `return comment "cb-lan-inherit"`)
			checked = true
		}
		n.AdminInherited = n.Gateway == "" && inherited
	}
	// 所有热点共用一次控制口查询的时间预算, 避免接口重载时逐个累加超时.
	probe, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	for i := range cfg.Networks {
		n := &cfg.Networks[i]
		n.setRuntime(probe, cfg.Runtime[n.ID])
	}
	cfg.sampleTraffic(ctx, c, os.DirFS(filepath.Join(c.wifiRoot, "/")))
	return cfg.config(), nil
}

func (c *Client) writeWiFi(ctx context.Context, change wifiChange) (wifiResult, error) {
	var reply struct {
		wifiResult
		Recover []string      `json:"recover"`
		Blocks  []DeviceBlock `json:"blocks"`
	}
	run, script := c.runWiFiScript, wifiWriteCode
	if change.Radio != nil {
		run, script = c.runUCIScript, wifiRadioWriteCode
	} else if change.Block != nil {
		run, script = c.runUCIScript, deviceBlockWriteCode
	}
	if err := run(ctx, script, change, &reply); err != nil {
		return wifiResult{}, err
	}
	if len(reply.Recover) > 0 {
		return wifiResult{State: "guarded"}, c.recoverBeforeWiFiWrite(ctx, change.Guarded, reply.Recover)
	}
	result := reply.wifiResult
	if change.Block != nil {
		switch result.State {
		case "unsupported":
			return wifiResult{}, ErrDeviceBlockUnsupported
		case "changed":
			if err := validateDeviceBlocks(reply.Blocks); err != nil {
				return wifiResult{}, err
			}
			change.Block.current = reply.Blocks
			return wifiResult{}, ErrDeviceBlockChanged
		}
	}
	if result.Current != "" && !wifiManagedName.MatchString(result.Current) {
		return wifiResult{}, errResponse
	}
	switch result.State {
	case "invalid":
		return wifiResult{}, ErrInvalidWiFi
	case "conflict":
		return wifiResult{}, ErrWiFiConflict
	case "same":
		// 迁移共享网段必须写入无线引用. 仅独立网段更新权限时可以跳过重载.
		if !change.Check && (change.Toggle != nil && change.Current != "" ||
			change.Toggle == nil && (change.Edit != nil || change.Power != nil || change.Bands != nil)) {
			return result, nil
		}
	case "checked":
		if change.Delete != nil && (result.Current == "") != (result.Zone == nil) {
			return wifiResult{}, errResponse
		}
		if change.Check && result.Before != "" && (change.Add == nil || result.Current == "") {
			return result, nil
		}
	case "ok":
		if change.Delete != nil && result.Current != "" && result.Current != change.Current {
			return wifiResult{}, errResponse
		}
		if !change.Check && result.Before != "" && result.After != "" {
			return result, nil
		}
	}
	return wifiResult{}, errResponse
}

func (c *Client) changeWiFi(ctx context.Context, change wifiChange) error {
	return c.applyWiFi(ctx, change, c)
}

func (c *Client) applyWiFi(ctx context.Context, change wifiChange, manager wifiNetworkManager) (err error) {
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 请求结束后即可展示待恢复状态. 记录清理失败由 finishWiFiJournal 单独标记.
	defer func() {
		switch err {
		case ErrWiFiEditPending, ErrWiFiRollback:
			c.noteWiFiRecovery(WiFiRetry)
		case ErrWiFiEditRecovered:
			if pending, readErr := c.wifiJournals(); readErr == nil && len(pending) == 0 && len(c.wifiCleanup) == 0 {
				c.wifiRecovery.Store(uint32(WiFiRecovered))
			}
		}
	}()
	// 在本次操作创建自己的恢复记录前取出已有网段, 直至写入完成一直持锁.
	change.Guarded, err = c.guardedWiFiNetworks(ctx, change)
	if err != nil {
		if err == errUnavailable {
			c.noteWiFiRecovery(WiFiRetry)
		}
		return err
	}
	var setup wifiProvision
	switch {
	case change.Radio != nil:
		change.Expect, err = c.checkRadio(ctx, change)
		if err != nil || change.Expect == "" {
			return err
		}
	case change.Delete != nil:
		setup.Journal, err = c.prepareWiFiDelete(ctx, &change)
	case change.Add != nil || change.Toggle != nil:
		setup, err = c.prepareWiFiAccess(ctx, &change, manager)
	}
	if err != nil {
		return err
	}
	if setup.Existing != nil {
		return c.editManagedWiFi(ctx, change, *setup.Existing)
	}
	// 仅修改 wireless 时也可能在 UCI 提交和 netifd 重载之间中断.
	if setup.Journal == nil && change.Add == nil && change.Toggle == nil {
		setup.Journal = change.reloadJournal()
		if err := c.beginWiFiJournal(ctx, *setup.Journal); err != nil {
			return err
		}
	}
	// 提交可能断开浏览器连接. 先持久化无线回滚, 再撤销网段.
	ctx = context.WithoutCancel(ctx)
	err = c.commitWiFi(ctx, change, manager, setup.Journal)
	if err == nil && change.Block != nil {
		// 重载命令返回后, netifd 和 hostapd 可能还在应用名单. 保留进度供后台继续核对.
		if err = change.Block.confirm(ctx, c, *setup.Journal.Reload); err == ErrWiFiEditPending {
			return err
		}
	}
	if err != nil && err != ErrWiFiRollback && setup.Undo != nil && setup.Undo(ctx) != nil {
		err = ErrWiFiRollback
	}
	if err != ErrWiFiRollback {
		c.finishWiFiJournal(ctx, setup.Journal)
	}
	return err
}

func (c *Client) commitWiFi(ctx context.Context, change wifiChange, manager wifiNetworkManager, journal *wifiJournal) error {
	// 以旧 UCI 和旧接口的对应关系结算流量, 同时覆盖网卡参数和 MAC 名单触发的重载.
	if c.BeforeWiFiCommit != nil {
		c.BeforeWiFiCommit(ctx)
	}
	start := time.Now()
	result, err := c.writeWiFi(ctx, change)
	// 预检转入恢复流程时没有提交新配置, 恢复结果由原操作记录.
	if result.State == "same" || result.State == "guarded" {
		return err
	}
	logStep(ctx, "wifi.commit", start, err)
	if err != nil {
		// 命令可能在 UCI 已提交后中断. 无线文件的真实状态决定恢复方向.
		if journal != nil && (change.Delete != nil || journal.Reload != nil) && (err == errUnavailable || err == errResponse) {
			return ErrWiFiRollback
		}
		return err
	}
	// 单独编辑名称, 密码, 频段和启用状态时, 全部接口来自同一次原子提交.
	// 在重载前同步正式文件和目录, 让 OpenWrt 开机时读取完整的无线配置.
	if c.syncWiFiConfig("wireless") != nil {
		err = errUnavailable
	} else {
		err = c.reloadWiFi(ctx)
	}
	if err == nil && change.Delete != nil && result.Current != "" {
		if journal == nil || journal.Name != result.Current {
			return ErrWiFiRollback
		}
		err = manager.removeWiFiNetwork(ctx, result.Current, journal.Zone)
		if err == ErrWiFiRollback {
			// 网段只恢复了一部分时, 保留无线删除结果, 交由后台继续清理.
			return err
		}
	}
	if err != nil {
		// 恢复配置并重新加载都成功后才记为回滚完成.
		start := time.Now()
		undoErr := c.runUCIScript(ctx, wifiRollbackCode, result, nil)
		if undoErr == nil {
			undoErr = c.syncWiFiConfig("wireless")
		}
		if undoErr == nil {
			undoErr = c.reloadWiFi(ctx)
		}
		logStep(ctx, "wifi.rollback", start, undoErr)
		if undoErr != nil {
			return ErrWiFiRollback
		}
		return err
	}
	return nil
}

func (c *Client) reloadWiFi(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	start := time.Now()
	err := c.run(exec.CommandContext(ctx, "/sbin/wifi", "reload"))
	logStep(ctx, "wifi.reload", start, err)
	if err != nil {
		return errUnavailable
	}
	return nil
}
