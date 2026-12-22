package rulesync

import (
	"context"
	"errors"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

type Scheduler interface {
	RuleSyncSchedule(context.Context, bool) (openwrt.RuleSyncSchedule, error)
	SetRuleSyncSchedule(context.Context, bool, bool, string) error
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
	root   string
	device Device
	rules  Rules
}

func New(root string, device Device, rules Rules) *Manager {
	return &Manager{root, device, rules}
}

type Job struct {
	*Manager
	hosts bool
}

func (m *Manager) For(hosts bool) Job { return Job{m, hosts} }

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
	for _, hosts := range []bool{false, true} {
		release, err := m.For(hosts).lock()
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
		if action == "clear" {
			for _, hosts := range []bool{false, true} {
				enabled, err := m.device.RuleSyncEnabled(hosts)
				if err != nil {
					return Settings{}, err
				}
				if enabled {
					return Settings{}, errors.New("请先关闭分流规则和域名映射的 WebDAV 同步")
				}
			}
		}
		// 更换目录或账号前清理旧目录的锁. 仅更新密码时保留端点, 可用新凭据重试清理.
		for _, hosts := range []bool{false, true} {
			j := m.For(hosts)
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
	return s.settings(), m.write(filename, s)
}
