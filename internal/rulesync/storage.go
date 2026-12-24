package rulesync

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
	"capybara/internal/webdav"
)

var (
	ErrStorage = errors.New("请检查 WebDAV 配置文件、权限和存储空间")
	ErrChanged = errors.New("设置或规则已变化, 请核对最新状态后重试")
	ErrBusy    = errors.New("正在处理 WebDAV 同步, 请稍后重试")
)

const filename = "webdav.json"

// 配置更换目录或用户时生成新标识, 旧端点的快照只能由原端点使用.
type settings struct {
	Revision string        `json:"revision"`
	Endpoint string        `json:"endpoint"`
	Config   webdav.Config `json:"config"`
}

type saved struct {
	TaskRetry  bool              `json:"taskRetry,omitempty"`
	Endpoint   string            `json:"endpoint"`
	Verified   string            `json:"verified"`
	LockMethod webdav.LockMethod `json:"lockMethod,omitempty"`
	Owner      string            `json:"owner,omitempty"`
	Base       []item            `json:"base"`
	LastAt     int64             `json:"lastAt"`
	Error      string            `json:"error,omitempty"`
	Missing    string            `json:"missing,omitempty"`
	Conflict   *comparison       `json:"conflict,omitempty"`
	Review     bool              `json:"review,omitempty"`
	Upload     []item            `json:"upload"`
	Pending    *pending          `json:"pending,omitempty"`
}

type comparison struct {
	Local     string     `json:"local"`
	ETag      string     `json:"etag"`
	Conflicts []Conflict `json:"conflicts"`
}

func newRevision() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (m *Manager) path(name string) (string, error) {
	dir, err := layout.DataDir(m.root)
	if err != nil {
		return "", ErrStorage
	}
	return filepath.Join(dir, name), nil
}

// 进程锁只串行化同步和连接设置, 网络等待期间允许继续编辑代理规则.
func (j Job) lock() (func(), error) {
	path, err := j.path(j.file())
	if err != nil {
		return nil, err
	}
	f, err := rebootlock.Exclusive(path + ".lock")
	if errors.Is(err, rebootlock.ErrBusy) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, ErrStorage
	}
	return func() { f.Close() }, nil
}

func (j Job) running() bool {
	path, err := j.path(j.file())
	if err != nil {
		return false
	}
	f, err := os.OpenFile(path+".lock", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

const outletFile = "webdav-proxy-outlets.json"

func (j Job) file() string {
	switch j.resource {
	case webdav.ProxyOutlets:
		return outletFile
	case webdav.Tasks:
		return "webdav-tasks.json"
	case webdav.Subscriptions:
		return "webdav-dns-subscriptions.json"
	case webdav.Hosts:
		return "webdav-hosts.json"
	default:
		return "webdav-rules.json"
	}
}

func (m *Manager) load() (settings, error) {
	s := settings{Revision: openwrt.Revision("webdav-empty")}
	if err := m.read(filename, &s); err != nil || !openwrt.ValidRevision(s.Revision) {
		return settings{}, ErrStorage
	}
	if s.Config != (webdav.Config{}) {
		if c, err := s.Config.Normalize(); err != nil || c != s.Config || !openwrt.ValidRevision(s.Endpoint) {
			return settings{}, ErrStorage
		}
	}
	return s, nil
}

func (j Job) state(c settings) (saved, error) {
	var record struct {
		saved
		UseMove bool `json:"useMove"`
	}
	if err := j.read(j.file(), &record); err != nil {
		return saved{}, err
	}
	s := record.saved
	if s.Endpoint != c.Endpoint {
		return saved{Endpoint: c.Endpoint}, nil
	}
	// 旧版 MOVE 记录保留原锁归属供恢复使用. 下次同步重新验证服务端的覆盖行为.
	if record.UseMove {
		if s.LockMethod != "" {
			return saved{}, ErrStorage
		}
		s.LockMethod, s.Verified = webdav.LockMove, ""
	}
	if s.LockMethod != "" && !s.LockMethod.Valid() {
		return saved{}, ErrStorage
	}
	if s.Owner != "" && (s.LockMethod == "" || !openwrt.ValidRevision(s.Owner)) {
		return saved{}, ErrStorage
	}
	// 单向备份只持久化写锁和状态. 双向同步的本地应用日志仅供规则资源使用.
	if j.resource == webdav.Tasks {
		if s.Pending != nil || s.Base != nil || s.Upload != nil || s.Conflict != nil || s.Missing != "" || s.Review {
			return saved{}, ErrStorage
		}
		return s, nil
	}
	if j.resource == webdav.Hosts && j.extended() {
		s.Base = upgradeHosts(s.Base)
		s.Upload = upgradeHosts(s.Upload)
		if s.Pending != nil {
			s.Pending.Target = upgradeHosts(s.Pending.Target)
			s.Pending.Remote = upgradeHosts(s.Pending.Remote)
		}
	}
	if (s.Base != nil && j.validate(s.Base) != nil) || (s.Upload != nil && j.validate(s.Upload) != nil) || (s.Pending != nil && !j.validPending(s.Pending)) {
		return saved{}, ErrStorage
	}
	return s, nil
}

func stateLimit(name string) int64 {
	// 代理快照可包含大批节点. 中断恢复时需同时保存基线, 目标及远端版本.
	if name == outletFile {
		return 20 << 20
	}
	return 3 << 20
}

func (m *Manager) read(name string, out any) error {
	path, err := m.path(name)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return ErrStorage
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 || st.Size() > stateLimit(name) || st.Sys().(*syscall.Stat_t).Nlink != 1 ||
		st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return ErrStorage
	}
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return ErrStorage
	}
	return nil
}

func (j Job) save(s saved) error { return j.write(j.file(), s) }

func (m *Manager) write(name string, s any) error {
	path, err := m.path(name)
	if err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil || int64(len(data)) > stateLimit(name) {
		return ErrStorage
	}
	// 周期检查和恢复共用同一文件, 原子替换前将全部内容刷盘.
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".webdav-")
	if err != nil {
		return ErrStorage
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return ErrStorage
	}
	if os.Rename(tmp.Name(), path) != nil {
		return ErrStorage
	}
	f, err := os.Open(dir)
	if err != nil {
		return ErrStorage
	}
	defer f.Close()
	if f.Sync() != nil {
		return ErrStorage
	}
	return nil
}
