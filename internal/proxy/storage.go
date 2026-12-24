package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"capybara/internal/atomicfile"
)

const (
	configFile   = "config.json"
	templateFile = "template.json"
	journalFile  = "transaction.json"
	maxConfig    = 4 << 20
)

var (
	ErrStorage = errors.New("无法读写代理配置, 请检查文件权限和存储空间")
	idPattern  = regexp.MustCompile("^[sg][0-9a-f]{16}$")
	keyPattern = regexp.MustCompile("^[0-9a-f]{64}$")
)

// ValidOutletID 校验订阅或本地分组的稳定 ID, 是否存在由管理器持锁核对.
func ValidOutletID(id string) bool {
	return idPattern.MatchString(id)
}

func (m *Manager) path(name string) string { return filepath.Join(m.root, name) }
func directory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return ErrStorage
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return ErrConflict
	}
	return nil
}

func readFile(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrStorage
	}
	if !st.Mode().IsRegular() || st.Size() > maxConfig*6 || st.Size() == 0 {
		return nil, ErrConflict
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrStorage
	}
	return data, nil
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// 文件在同一目录内落盘后替换. 新建文件时防止覆盖另一个进程刚写入的同名文件.
func atomicWrite(path string, data []byte, create bool) error {
	return writeMode(path, data, create, 0600)
}

func writeMode(path string, data []byte, create bool, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".proxy-")
	if err != nil {
		return ErrStorage
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return ErrStorage
	}
	if create {
		err = atomicfile.RenameNew(f.Name(), path)
	} else {
		err = os.Rename(f.Name(), path)
	}
	if errors.Is(err, fs.ErrExist) {
		return ErrConflict
	}
	if err != nil || syncDir(dir) != nil {
		return ErrStorage
	}
	return nil
}

func discard(path string) error {
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return ErrConflict
	}
	if os.Remove(path) != nil || syncDir(filepath.Dir(path)) != nil {
		return ErrStorage
	}
	return nil
}

func decode(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrConflict
	}
	return nil
}

func loadConfig(data []byte) (Config, error) {
	var c Config
	if data == nil {
		return c, nil
	}
	if len(data) > maxConfig || decode(data, &c) != nil || !keyPattern.MatchString(c.Secret) || c.Enabled && c.Version == "" {
		return c, ErrConflict
	}
	if c.Relay != "" && (c.Version == "" || !keyPattern.MatchString(c.Relay)) {
		return c, ErrConflict
	}
	if c.NodeDNS != nil && (c.NodeDNS.Revision != "" || c.NodeDNS.LastResult != "" || !c.NodeDNS.Valid()) {
		return c, ErrConflict
	}
	if !loadKernel(c.Version, &c.Kernel) || !loadKernel(c.Previous, &c.PreviousKernel) ||
		c.Previous != "" && (c.Version == "" || c.Previous == c.Version) {
		return c, ErrConflict
	}
	for i := range c.Subscriptions {
		s := &c.Subscriptions[i]
		s.UpdateHours = s.hours()
		if !validUpdateHours(s.UpdateHours) || s.AutoUpdate != (s.UpdateHours > 0) {
			return c, ErrConflict
		}
		if _, err := parseSubscriptionURL(s.URL); err != nil || !ValidOutletID(s.ID) {
			return c, ErrConflict
		}
	}
	for _, g := range c.Groups {
		if !ValidOutletID(g.ID) || c.checkMembers(g.Members) != nil {
			return c, ErrConflict
		}
	}
	if c.SubscriptionOrder != nil && orderedOutlets(c.Subscriptions, c.SubscriptionOrder) == nil {
		return c, ErrConflict
	}
	if c.GroupOrder != nil && orderedOutlets(c.Groups, c.GroupOrder) == nil {
		return c, ErrConflict
	}
	for _, id := range []string{c.Rules.UpdateTarget, c.ProgramUpdateTarget} {
		if id != "" && !c.hasOutlet(id) {
			return c, ErrConflict
		}
	}
	if len(c.RuleIDs) > 0 {
		if len(c.RuleIDs) != len(c.Rules.Direct)+len(c.Rules.Proxy) || ValidateSyncRules(c.syncRules()) != nil {
			return c, ErrConflict
		}
		for _, row := range c.syncRules() {
			if c.RuleIDs[row.Value] != row.ID {
				return c, ErrConflict
			}
		}
	}
	for value, remark := range c.Rules.Remarks {
		if remark == "" || !validRuleRemark(remark) || value == "" || normalizeRule(value) != value ||
			!slices.Contains(c.Rules.Direct, value) && !slices.Contains(c.Rules.Proxy, value) {
			return c, ErrConflict
		}
	}
	for _, d := range c.Devices {
		if !ValidOutletID(d.Target) {
			return c, ErrConflict
		}
	}
	return c, nil
}

func (m *Manager) load() (Config, []byte, error) {
	if err := m.checkLayout(); err != nil {
		return Config{}, nil, err
	}
	data, err := readFile(m.path(configFile))
	if err != nil {
		return Config{}, nil, err
	}
	c, err := loadConfig(data)
	return c, data, err
}

// 仅修改备注或标签顺序时, 持锁核对现场并原子替换设置文件, 保持 Mihomo 配置和服务状态.
func (m *Manager) saveSettings(before image, c Config) error {
	data, err := json.Marshal(c)
	if err != nil || len(data) > maxConfig {
		return ErrInvalid
	}
	if err := m.verifyFiles(before, before); err != nil {
		return err
	}
	if bytes.Equal(data, before.Settings) {
		return nil
	}
	if err := atomicWrite(m.path(configFile), data, false); err != nil {
		return err
	}
	after := image{Settings: data, Template: before.Template}
	return m.verifyFiles(after, after)
}
