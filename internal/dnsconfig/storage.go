package dnsconfig

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/layout"
	"capybara/internal/rebootlock"
)

const (
	configFile  = "config.json"
	journalFile = "transaction.json"
)

func (m *Manager) path(name string) string { return filepath.Join(m.root, name) }

// 旧目录迁移期间, cron 和面板都应继续保护旧配置中的出口引用, 避免另建空目录.
func (m *Manager) checkRoot() error {
	if m.root == Root && layout.CheckService("/", Root) != nil {
		return ErrConflict
	}
	return nil
}

func (m *Manager) lock(name string) (func(), error) {
	if err := m.checkRoot(); err != nil {
		return nil, err
	}
	if !layout.TrustedDir(filepath.Dir(m.root)) {
		return nil, ErrStorage
	}
	if err := os.Mkdir(m.root, 0700); err != nil && !os.IsExist(err) {
		return nil, ErrStorage
	}
	st, err := os.Lstat(m.root)
	if err != nil || st.Mode().Perm() != 0700 || !layout.TrustedDir(m.root) {
		return nil, ErrStorage
	}
	f, err := rebootlock.Exclusive(m.path(name + ".lock"))
	if errors.Is(err, rebootlock.ErrBusy) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, ErrStorage
	}
	return func() { f.Close() }, nil
}

// HTTP 回复和 WebDAV 读回可与同一次保存触发的后台刷新重叠.
// 在版本检查前等待短暂的落盘, 全程使用同一把跨进程锁.
func (m *Manager) configLock(ctx context.Context) (func(), error) {
	deadline := time.Now().Add(30 * time.Second)
	for {
		unlock, err := m.lock("config")
		if !errors.Is(err, ErrBusy) || time.Now().After(deadline) {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, ErrBusy
		case <-time.After(40 * time.Millisecond):
		}
	}
}
func (m *Manager) downloading() bool {
	f, err := os.OpenFile(m.path("download.lock"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

func (m *Manager) read(name string, out any) (bool, error) {
	f, err := os.OpenFile(m.path(name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, ErrStorage
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 || st.Size() > 4<<20 || st.Sys().(*syscall.Stat_t).Nlink != 1 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return false, ErrStorage
	}
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return false, ErrStorage
	}
	return true, nil
}
func (m *Manager) syncDir() error {
	d, err := os.Open(m.root)
	if err != nil {
		return ErrStorage
	}
	defer d.Close()
	if d.Sync() != nil {
		return ErrStorage
	}
	return nil
}
func (m *Manager) write(name string, b []byte) error {
	path := m.path(name)
	if st, err := os.Lstat(path); err == nil {
		if st.Mode() != 0600 || st.Sys().(*syscall.Stat_t).Nlink != 1 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return ErrConflict
		}
		if st.Size() == int64(len(b)) && len(b) < 1<<20 {
			if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
				return nil
			}
		}
	} else if !os.IsNotExist(err) {
		return ErrStorage
	}
	f, err := os.CreateTemp(m.root, ".publish-")
	if err != nil {
		return ErrStorage
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err != nil || e != nil || os.Rename(f.Name(), path) != nil {
		return ErrStorage
	}
	return m.syncDir()
}
func (m *Manager) save(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return ErrStorage
	}
	return m.write(name, b)
}

func (m *Manager) load() (config, error) {
	var c config
	ok, err := m.read(configFile, &c)
	if err != nil {
		return c, err
	}
	if !ok {
		// 首次从 UCI 迁移时尚无清单. 已发布规则而定义丢失时先保护运行现场.
		if b, err := m.raw("rules"); err != nil || len(b) > 0 {
			return c, ErrConflict
		}
		c = config{Rules: []dnsrules.Rule{}, Caches: map[string]Cache{}}
	}
	if c.Caches == nil || c.Rules == nil {
		return c, ErrStorage
	}
	err = c.restoreSubscriptions()
	return c, err
}

// 引用检查在代理锁内完成, 始终保护可以恢复到的两个版本.
func (m *Manager) UsesOutlet(id string) (bool, error) {
	if err := m.checkRoot(); err != nil {
		return false, err
	}
	var t transaction
	if ok, err := m.read(journalFile, &t); err != nil {
		return false, err
	} else if ok {
		if uses(t.Before, id) || uses(t.After, id) {
			return true, nil
		}
	}
	var c config
	_, err := m.read(configFile, &c)
	return uses(c, id), err
}
func uses(c config, id string) bool {
	for _, s := range c.Subscriptions {
		if s.Target == id {
			return true
		}
	}
	return false
}
func (m *Manager) prune(c config) {
	keep := map[string]bool{}
	for _, v := range c.Caches {
		keep["feed-"+v.Digest] = true
	}
	entries, _ := os.ReadDir(m.root)
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "feed-") && len(n) == 69 && strings.Trim(n[5:], "0123456789abcdef") == "" && !keep[n] && e.Type().IsRegular() {
			_ = os.Remove(m.path(n))
		}
	}
}

// 未变化的列表只记录检查时间. 完整性异常时重建缓存.
func (m *Manager) storeCache(digest string, body []byte) error {
	name := "feed-" + digest
	if f, err := os.OpenFile(m.path(name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0); err == nil {
		defer f.Close()
		if st, err := f.Stat(); err == nil && st.Mode() == 0600 && st.Size() == int64(len(body)) {
			h := sha256.New()
			if _, err := io.Copy(h, f); err == nil && hex.EncodeToString(h.Sum(nil)) == digest {
				return nil
			}
		}
	}
	return m.write(name, body)
}
