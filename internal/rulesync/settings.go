package rulesync

import (
	"context"
	"errors"
	"sync"

	"capybara/internal/dnsconfig"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

type Scheduler interface {
	RuleSyncSchedule(context.Context, bool) (openwrt.RuleSyncSchedule, error)
	SetSyncPlan(context.Context, string, bool, openwrt.SyncPlan, string) error
	RecoverRuleSyncSchedule(context.Context) error
	RuleSyncEnabled(bool) (bool, error)
}

type Device interface {
	Scheduler
	Hosts(context.Context) ([]openwrt.Host, error)
	SetHosts(context.Context, string, []openwrt.Host) error
}

type Rules interface {
	ReadRules() ([]proxy.SyncRule, error)
	ApplyRules(context.Context, string, []proxy.SyncRule) error
}

type Manager struct {
	root    string
	device  Device
	rules   Rules
	outlets outletStore
	dns     *dnsconfig.Manager
	tasks   TaskStore
	// 仅串行化任务备份设置的本地提交和删除确认. 上传期间仍可编辑或删除任务.
	taskSettings sync.Mutex
}

func New(root string, device Device, rules Rules) *Manager {
	outlets, _ := rules.(outletStore)
	return &Manager{root: root, device: device, rules: rules, outlets: outlets}
}

type Job struct {
	*Manager
	resource webdav.Resource
}

func (m *Manager) For(hosts bool) Job {
	if hosts {
		return m.Job(webdav.Hosts)
	}
	return m.Job(webdav.ProxyRules)
}

type Settings struct {
	Revision    string `json:"revision"`
	Address     string `json:"address"`
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
}

func (s settings) settings() Settings {
	return Settings{s.Revision, s.Config.Address, s.Config.Username, s.Config.Password != ""}
}

func (m *Manager) Settings() (Settings, error) {
	s, err := m.load()
	return s.settings(), err
}

func (m *Manager) Configure(ctx context.Context, action, revision string, cfg webdav.Config) (Settings, error) {
	for _, j := range m.jobs() {
		release, err := j.lock()
		if err != nil {
			return Settings{}, err
		}
		defer release()
	}
	s, err := m.load()
	if err != nil {
		return Settings{}, err
	}
	if revision != s.Revision {
		return Settings{}, ErrChanged
	}
	switch action {
	case "test", "save":
		cfg, err = cfg.Normalize()
		if err != nil {
			return Settings{}, err
		}
		// 编辑时仅向同一目录、同一账号复用原密码. 更换地址的测试也遵守此规则.
		if cfg.Address == s.Config.Address && cfg.Username == s.Config.Username && cfg.Password == "" {
			cfg.Password = s.Config.Password
		}
		if action == "test" {
			return s.settings(), cfg.Test(ctx)
		}
	case "clear":
		if cfg != (webdav.Config{}) {
			return Settings{}, ErrInvalid
		}
	default:
		return Settings{}, ErrInvalid
	}
	if cfg == s.Config {
		return s.settings(), nil
	}
	if cfg.Address != s.Config.Address || cfg.Username != s.Config.Username {
		// 订阅地址可能包含凭据, 任务备份含明文脚本. 在新目录由用户重新开启.
		if m.outlets != nil {
			on, err := m.Job(webdav.ProxyOutlets).enabled()
			if err != nil {
				return Settings{}, err
			}
			if on {
				return Settings{}, errors.New("请先关闭代理订阅与分组的自动同步, 再更换目录或账号")
			}
		}
		if m.tasks != nil {
			on, err := m.Job(webdav.Tasks).enabled()
			if err != nil {
				return Settings{}, err
			}
			if on {
				return Settings{}, errors.New("请先关闭定时任务的 WebDAV 自动备份, 再更换目录或账号")
			}
		}
		if action == "clear" {
			for _, j := range m.jobs() {
				enabled, err := j.enabled()
				if err != nil {
					return Settings{}, err
				}
				if enabled {
					return Settings{}, errors.New("请先关闭分流规则, 域名规则和订阅的 WebDAV 同步")
				}
			}
		}
		// 更换目录或账号前清理旧目录的锁. 仅更新密码时保留端点, 可用新凭据重试清理.
		for _, j := range m.jobs() {
			prev, err := j.state(s)
			if err != nil {
				return Settings{}, err
			}
			if err := j.recoverPending(ctx, s, &prev); err != nil {
				return Settings{}, err
			}
		}
		s.Endpoint = newRevision()
	}
	s.Revision, s.Config = newRevision(), cfg
	m.taskSettings.Lock()
	defer m.taskSettings.Unlock()
	return s.settings(), m.write(filename, s)
}
