package dnsconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"

	"capybara/internal/dnsrules"
	"capybara/internal/openwrt"
)

var ErrTooMany = errors.New("启用的订阅合计超过 80 万条, 请减少订阅")

type transaction struct {
	Before, After  config
	Hosts, Target  []openwrt.Host
	Previous, Next []byte
	Original       string
	Committed      bool
}

func (c config) manifest() ([]byte, error) {
	x := dnsrules.Manifest{}
	active := false
	for _, r := range c.Rules {
		if r.Enabled {
			x.Rules = append(x.Rules, r)
			if !managed(r) {
				active = true
			}
		}
	}
	count := 0
	for _, s := range c.Subscriptions {
		v := c.Caches[s.ID]
		if s.Enabled && v.Digest != "" {
			count += v.Count
			if count > dnsrules.MaxRecords {
				return nil, ErrTooMany
			}
			x.Sources = append(x.Sources, dnsrules.Source{ID: s.ID, Name: s.Name, Digest: v.Digest, Count: v.Count})
		}
	}
	if !active && len(x.Sources) == 0 {
		return nil, nil
	}
	return json.Marshal(x)
}

func (m *Manager) raw(name string) ([]byte, error) {
	path := m.path(name)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || st.Mode() != 0600 || st.Size() > 1<<20 {
		return nil, ErrConflict
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrStorage
	}
	return b, nil
}

// 写入顺序为恢复快照, UCI, 运行清单与服务, cron, 本地配置, 最后提交标记.
// 故障恢复只接受快照中的两种可辨认状态, 外部修改交由管理员核对.
func (m *Manager) commit(ctx context.Context, old, next config, hosts, target []openwrt.Host) error {
	before, err := m.raw("rules")
	if err != nil {
		return err
	}
	after, err := next.manifest()
	if err != nil {
		return err
	}
	prev, err := m.raw(configFile)
	if err != nil {
		return err
	}
	tx := transaction{Before: old, After: next, Hosts: hosts, Target: target, Previous: before, Next: after, Original: openwrt.Revision(prev)}
	if err := m.save(journalFile, tx); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	apply := func() error {
		if !slices.Equal(hosts, target) {
			if err := m.device.SetHosts(ctx, openwrt.HostsRevision(hosts), target); err != nil {
				return err
			}
		}
		if err := m.deploy(ctx, old, next, before, after); err != nil {
			return err
		}
		if err := m.save(configFile, next); err != nil {
			return err
		}
		tx.Committed = true
		return m.save(journalFile, tx)
	}
	if err := apply(); err != nil {
		if e := m.recoverLocked(ctx); e != nil {
			return errors.Join(err, e)
		}
		return err
	}
	return m.finish(next)
}

func (m *Manager) deploy(ctx context.Context, from, to config, old, next []byte) error {
	if !bytes.Equal(old, next) {
		if err := m.write("rules", next); err != nil {
			return err
		}
		if err := m.apply(ctx, len(next) > 0); err != nil {
			return errors.Join(ErrApply, err)
		}
	}
	if from.scheduled() != to.scheduled() {
		if err := m.device.SetDNSUpdates(ctx, to.scheduled()); err != nil {
			return errors.Join(ErrApply, err)
		}
	}
	return nil
}

func (m *Manager) finish(c config) error {
	if err := os.Remove(m.path(journalFile)); err != nil && !os.IsNotExist(err) {
		return ErrStorage
	}
	if err := m.syncDir(); err != nil {
		return err
	}
	m.prune(c)
	return nil
}
func (m *Manager) Pending() bool {
	_, err := os.Lstat(m.path(journalFile))
	return !os.IsNotExist(err)
}
func (m *Manager) recoverLocked(ctx context.Context) error {
	var tx transaction
	if ok, err := m.read(journalFile, &tx); err != nil || !ok {
		return err
	}
	if tx.Committed {
		return m.finish(tx.After)
	}
	data, err := m.raw(configFile)
	if err != nil {
		return err
	}
	after, _ := json.Marshal(tx.After)
	before, _ := json.Marshal(tx.Before)
	if openwrt.Revision(data) != tx.Original && !bytes.Equal(data, after) && !bytes.Equal(data, before) {
		return ErrConflict
	}
	actual, err := m.raw("rules")
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, tx.Previous) && !bytes.Equal(actual, tx.Next) {
		return ErrConflict
	}
	if !slices.Equal(tx.Hosts, tx.Target) {
		current, err := m.device.Hosts(ctx)
		if err != nil {
			return err
		}
		if !slices.Equal(current, tx.Target) && !slices.Equal(current, tx.Hosts) {
			return ErrConflict
		}
		if err := m.device.SetHosts(ctx, openwrt.HostsRevision(tx.Target), tx.Hosts); err != nil {
			return err
		}
	}
	if err := m.deploy(ctx, tx.After, tx.Before, tx.Next, tx.Previous); err != nil {
		return err
	}
	if bytes.Equal(data, after) {
		if err := m.save(configFile, tx.Before); err != nil {
			return err
		}
	}
	return m.finish(tx.Before)
}

func (m *Manager) Recover(ctx context.Context) error {
	if _, err := os.Lstat(m.root); os.IsNotExist(err) {
		return nil
	}
	unlock, err := m.lock("config")
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.recoverLocked(ctx); err != nil {
		return err
	}
	c, hosts, err := m.current(ctx)
	if err != nil {
		return err
	}
	data, err := m.raw("rules")
	if err != nil {
		return err
	}
	want, err := c.manifest()
	if err != nil {
		return err
	}
	if !bytes.Equal(data, want) {
		if err := m.commit(ctx, c, c, hosts, hosts); err != nil {
			return err
		}
	} else if len(want) > 0 {
		if err := m.apply(ctx, true); err != nil {
			return err
		}
	}
	if c.scheduled() {
		return m.device.SetDNSUpdates(ctx, true)
	}
	return nil
}
