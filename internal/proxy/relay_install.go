package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"

	"capybara/internal/doh"
)

// 每版转发器按内容命名, 保留原程序直至事务提交. 升级或回滚从同一份配置选择版本.
var relayDigest = sync.OnceValue(func() string {
	f, err := platformFiles.Open("assets/dnsrelay")
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
})

// 独立域名规则服务安装程序副本. 代理停用, 升级或移除后仍可继续运行.
func DNSRelayBinary() (string, []byte, error) {
	data, err := platformFiles.ReadFile("assets/dnsrelay")
	if err != nil || relayDigest() == "" {
		return "", nil, ErrStorage
	}
	return relayDigest(), data, nil
}

func (m *Manager) relayPath(hash string) string { return m.path("dnsrelay-" + hash) }

func verifyRelay(path, hash string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > 16<<20 {
		return ErrConflict
	}
	return verifyBinary(path, release{Size: st.Size(), Digest: hash})
}

func (m *Manager) ensureRelay(hash string) error {
	if hash == "" {
		return nil
	}
	path := m.relayPath(hash)
	if err := verifyRelay(path, hash); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if hash != relayDigest() {
		return ErrConflict
	}
	data, err := platformFiles.ReadFile("assets/dnsrelay")
	if err != nil {
		return ErrStorage
	}
	// 发布前已在事务中写入目标摘要. 可执行权限与文件内容一起原子提交.
	if err := writeMode(path, data, true, 0700); err != nil {
		return err
	}
	return verifyRelay(path, hash)
}
func (m *Manager) removeRelay(hash string) error {
	path := m.relayPath(hash)
	err := verifyRelay(path, hash)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return discard(path)
}

// 旧版已启用的代理随启动恢复流程迁移, 停用的服务留到下次启用时更新.
// 缺 CA 包时保留可用的原服务, 由用户点击修复后安装依赖.
func (m *Manager) migrateRelay(ctx context.Context) error {
	c, data, err := m.load()
	if err != nil || !c.Enabled || c.Relay == relayDigest() {
		return err
	}
	if m.root == Root && !exists(caBundle) {
		return nil
	}
	before, err := m.snapshot(c, data)
	if err != nil {
		return err
	}
	if err := m.preflight(ctx, c); err != nil {
		return err
	}
	return m.commit(ctx, before, c, nil, func(Progress) {})
}

func (m *Manager) checkRelayChange(ctx context.Context, before image, next Config) error {
	prev, err := loadConfig(before.Settings)
	if err != nil {
		return err
	}
	// 首台设备启用隧道时再检查新增端口. 端口冲突时仍可停用或卸载服务.
	if next.Enabled && m.root == Root {
		if !exists(caBundle) {
			return errRelayCA
		}
		if len(next.Devices) > 0 && (!prev.Enabled || prev.Relay == "" || len(prev.Devices) == 0) {
			if err := checkPorts(ctx, 19054, 19055); err != nil {
				return err
			}
		}
		// 仅首次启用更新入口时探测端口. 热切换出口时继续使用原监听地址.
		if next.ProgramUpdateTarget != "" && (!prev.Enabled || prev.ProgramUpdateTarget == "") {
			if err := checkPorts(ctx, programUpdatePort); err != nil {
				return err
			}
		}
		if err := checkDoHPort(ctx, before.Template, next); err != nil {
			return err
		}
	}
	if prev.Relay == next.Relay {
		return nil
	}
	if prev.Relay != "" {
		if err := verifyRelay(m.relayPath(prev.Relay), prev.Relay); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if next.Relay != "" {
		if _, err := os.Lstat(m.relayPath(next.Relay)); !errors.Is(err, fs.ErrNotExist) {
			return ErrConflict
		}
	}
	return nil
}

// 首次新增出口或从旧模板迁移时检查端口. 已启用入口的模板由 buildConfig
// 编码, 后续升级即使转发器摘要变化也可复用原监听.
func checkDoHPort(ctx context.Context, previous []byte, next Config) error {
	if !hasDoHOutlets(next) || bytes.Contains(previous, []byte(`"rule":"`+dohListener+`"`)) {
		return nil
	}
	return checkPorts(ctx, doh.ProxyPort)
}
