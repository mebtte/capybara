package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"capybara/internal/openwrt"
)

type Manager struct {
	mu            sync.Mutex
	verified      verifiedBinary
	latest        atomic.Pointer[kernelRelease]
	client        *http.Client
	deps          func(context.Context) error
	inspect       func(context.Context, string, string) error
	root          string
	apply         func(context.Context, Config, bool) error
	ready         func(context.Context, Config) bool
	check         func(Config, bool) error
	preflight     func(context.Context, Config) error
	dohReference  func(string) (bool, error)
	feedReference func(string) (bool, error)
}

func New() *Manager {
	return &Manager{
		root: Root, apply: platformApply, ready: coreReady, check: platformCheck, preflight: platformPreflight,
		client: downloadClient, deps: platformDeps, inspect: inspectKernel,
	}
}

// 设备配置只读取本地版本. 运行情况由列表在持有设备历史锁的操作结束后单独核验.
func (m *Manager) Devices() ([]Device, error) {
	c, _, err := m.load()
	// 列表仍可展示现有设备. 跨服务清理须等到服务确认完成, 避免把中间状态当作已删除.
	if err == nil && m.Pending() {
		return c.Devices, ErrBusy
	}
	return c.Devices, err
}

// 列表只探测本机控制器版本. 订阅, 规则和节点详情由代理面板按需加载.
func (m *Manager) DeviceProxyRunning(ctx context.Context) (bool, error) {
	c, _, err := m.load()
	if err != nil {
		return false, err
	}
	if m.Pending() {
		return false, ErrBusy
	}
	running := c.Enabled && m.ready(ctx, c)
	return running, ctx.Err()
}

func (m *Manager) State(ctx context.Context) (State, error) {
	c, _, err := m.load()
	if err != nil {
		return State{}, err
	}
	latest := m.latest.Load()
	target := targetKernel(c, latest)
	svc := Service{
		Revision: c.serviceRevision(), Installed: c.Version != "", Enabled: c.Enabled, Version: c.Version, Rollback: c.Previous != "",
		PackageRevision: target.revision(c), Recommended: target.version, DownloadURL: kernelURL(target.version), Size: target.archive.Size,
	}
	if latest != nil && svc.Installed {
		svc.Latest = latest.version
	}
	subIDs := outletIDs(c.Subscriptions, c.SubscriptionOrder)
	groupIDs := outletIDs(c.Groups, c.GroupOrder)
	s := State{
		Service: svc, Task: Task{State: "idle"},
		Subscriptions: orderedOutlets(c.Subscriptions, subIDs), SubscriptionOrderRevision: openwrt.Revision(subIDs),
		Groups: orderedOutlets(c.Groups, groupIDs), GroupOrderRevision: openwrt.Revision(groupIDs),
		Devices: slices.Clone(c.Devices), Rules: c.Rules, NodeDNS: c.nodeDNSState(),
		ProgramUpdateTarget: c.ProgramUpdateTarget, ProgramUpdateRevision: openwrt.Revision(c.ProgramUpdateTarget),
	}
	if s.Devices == nil {
		s.Devices = []Device{}
	}
	s.Rules.Revision = c.Rules.customRevision()
	s.Rules.UpdateRevision = openwrt.Revision(c.Rules.UpdateTarget)
	if s.Rules.Direct == nil {
		s.Rules.Direct = []string{}
	}
	if s.Rules.Proxy == nil {
		s.Rules.Proxy = []string{}
	}
	// 按展示顺序读取每个订阅的原始配置生成版本, 返回给页面前清除地址.
	for i, sub := range s.Subscriptions {
		s.Subscriptions[i].URL = ""
		s.Subscriptions[i].Revision = openwrt.Revision(sub)
		s.Subscriptions[i].Nodes = []Node{}
	}
	for i, g := range s.Groups {
		s.Groups[i].Revision = openwrt.Revision(g)
	}
	for i, d := range c.Devices {
		s.Devices[i].Revision = openwrt.Revision(d)
	}
	if c.Enabled {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		readCore(ctx, c, &s)
		if m.root == Root && s.Service.Running && s.NodeDNS.Enabled {
			s.NodeDNS.LastResult = readNodeDNSResult(runDir + "/node-dns.result")
		}
	}
	if svc.Installed {
		if _, err := m.snapshot(c, nil); err != nil {
			s.Service.Reason = err.Error()
		} else if _, err := os.Lstat(m.path("mihomo")); err != nil {
			s.Service.Reason = "内核文件缺失, 请重新安装"
		} else if err := m.check(c, true); err != nil {
			s.Service.Reason = err.Error()
		} else if c.Enabled && c.Relay != relayDigest() {
			s.Service.Reason = "代理 DNS 待升级, 请修复并启动"
		} else if c.Enabled && !s.Service.Running {
			s.Service.Reason = "代理服务未运行, 请检查配置后重试"
		}
	}
	if m.Pending() {
		// 正常应用也持有恢复记录. 只有写入已经结束且记录仍在时才显示待恢复提示.
		if m.mu.TryLock() {
			if m.Pending() {
				s.Service.Reason = "代理变更待恢复, 可在设置页查看进度"
			}
			m.mu.Unlock()
		} else {
			s.Service.Reason = ""
		}
	}
	return s, nil
}

func (m *Manager) Pending() bool {
	_, err := os.Lstat(m.path(journalFile))
	return !os.IsNotExist(err)
}

func (m *Manager) Recover(ctx context.Context) error {
	if _, err := os.Lstat(m.root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	release, err := m.lock()
	if err != nil {
		return err
	}
	defer release()
	if err := m.recoverLocked(ctx); err != nil {
		return err
	}
	return m.migrateRelay(ctx)
}

// 启动耗时任务前先拒绝已过期的版本. Execute 会在恢复现场后持锁复查.
func (m *Manager) Check(q Command) error {
	if m.Pending() {
		return nil
	}
	c, _, err := m.load()
	if err != nil {
		return err
	}
	return targetKernel(c, m.latest.Load()).check(c, q)
}

func (m *Manager) Execute(ctx context.Context, q Command, upload io.Reader, progress func(Progress)) error {
	release, err := m.lock()
	if err != nil {
		return err
	}
	defer release()
	if err := m.recoverLocked(ctx); err != nil {
		return err
	}
	c, data, err := m.load()
	if err != nil {
		return err
	}
	target := targetKernel(c, m.latest.Load())
	if err := target.check(c, q); err != nil {
		return err
	}
	if q.Action == "delete" && m.dohReference != nil {
		used, err := m.dohReference(q.ID)
		if err != nil {
			return errors.New("读取加密 DNS 配置失败, 请核对后重试")
		}
		if used {
			return errors.New("加密 DNS 正在使用此出口, 请先在 DNS 页面更换出口或停用 DoH")
		}
	}
	if q.Action == "delete" && m.feedReference != nil {
		used, err := m.feedReference(q.ID)
		if err != nil {
			return errors.New("读取域名规则订阅失败, 请核对后重试")
		}
		if used {
			return errors.New("域名规则订阅正在使用此出口, 请先在 DNS 页面更换请求出口")
		}
	}
	if progress == nil {
		progress = func(Progress) {}
	}
	if q.Action == "check-update" {
		progress(Progress{Message: "正在检查 Mihomo 更新"})
		return m.checkUpdate(ctx, c)
	}
	before, err := m.snapshot(c, data)
	if err != nil {
		return err
	}
	syncRuleMetadata := q.syncIDs != nil && c.Secret != "" &&
		slices.Equal(q.Direct, c.Rules.Direct) && slices.Equal(q.Proxy, c.Rules.Proxy)
	if q.Action == "group-order" || q.Action == "subscription-order" || syncRuleMetadata {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.edit(q); err != nil {
			return err
		}
		return m.saveSettings(before, c)
	}
	if old := q.Original; q.Action == "rule" && old != nil && old.Mode == q.Mode && old.Value == normalizeRule(q.Value) {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.Rules.applyEntry(q)
		return m.saveSettings(before, c)
	}
	if c.Secret == "" {
		c.Secret = randomHex(32)
	}
	if (c.Version != "" || q.Action == "install" || q.Action == "upload") && q.Action != "refresh" && q.Action != "test" && q.Action != "refresh-rules" {
		if err := m.preflight(ctx, c); err != nil {
			return err
		}
	}
	var prepare preparation
	switch q.Action {
	case "refresh", "test", "refresh-rules":
		if q.Action == "refresh-rules" {
			progress(Progress{Message: "正在更新域名和 IP 规则库"})
		}
		return coreAction(ctx, c, q.Action, q.ID)
	case "install", "upload", "update":
		if (q.Action == "upload") != (upload != nil) {
			return ErrPackage
		}
		if err := m.checkInstallPaths(c, target.version); err != nil {
			return err
		}
		target.selectPackage(&c)
		prepare = func(tmp string, next *Config) (bool, error) {
			staged, err := m.stage(ctx, next, upload, progress, tmp)
			if err != nil || !next.Enabled {
				return staged, err
			}
			progress(Progress{Message: "正在检查并安装代理组件"})
			return staged, m.deps(ctx)
		}
	case "start", "stop", "repair", "rollback", "uninstall":
		if err := changeService(&c, q.Action); err != nil {
			return err
		}
		if q.Action == "start" || q.Action == "repair" {
			prepare = func(string, *Config) (bool, error) {
				progress(Progress{Message: "正在检查并安装代理组件"})
				return false, m.deps(ctx)
			}
		}
	default:
		if err := c.edit(q); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.commit(ctx, before, c, prepare, progress); err != nil {
		return err
	}
	if q.Action == "uninstall" {
		m.latest.Store(nil)
	}
	return nil
}

func changeService(c *Config, action string) error {
	if c.Version == "" {
		return ErrOffline
	}
	switch action {
	case "uninstall":
		c.Enabled, c.Version, c.Previous = false, "", ""
		c.Kernel, c.PreviousKernel = nil, nil
		c.ProgramUpdateTarget = ""
	case "stop":
		c.Enabled = false
	case "rollback":
		if c.Previous == "" {
			return errors.New("暂无可回滚版本")
		}
		c.Version, c.Previous = c.Previous, c.Version
		c.Kernel, c.PreviousKernel = c.PreviousKernel, c.Kernel
	case "start", "repair":
		c.Enabled = true
	}
	return nil
}
