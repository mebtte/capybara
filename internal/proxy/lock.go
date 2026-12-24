package proxy

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"capybara/internal/layout"
)

// 目录冲突和文件系统能力需要人工核对, 临时读写故障由恢复调度器重试.
func layoutFailure(err error) error {
	if errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrExist) ||
		errors.Is(err, syscall.EXDEV) || errors.Is(err, layout.ErrExchangeUnsupported) {
		return ErrConflict
	}
	return ErrStorage
}

// 系统目录在独立脚本和面板间共享. 旧路径仍有数据时暂停读写,
// 避免新建空配置或把空列表同步到远端. 自定义目录保持独立.
func (m *Manager) checkLayout() error {
	if root, managed := strings.CutSuffix(m.root, Root); managed {
		if err := layout.CheckService(root, Root); err != nil {
			return layoutFailure(err)
		}
	}
	return nil
}

func (m *Manager) hasRoot() (bool, error) {
	if err := m.checkLayout(); err != nil {
		return false, err
	}
	_, err := os.Lstat(m.root)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// 面板与独立 cron 执行器共用代理目录锁. 配置和事务文件会通过改名替换.
func (m *Manager) lock() (func(), error) {
	if !m.mu.TryLock() {
		return nil, ErrBusy
	}
	if err := m.checkLayout(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if err := directory(m.root); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	f, err := os.OpenFile(m.root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		m.mu.Unlock()
		return nil, ErrStorage
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		m.mu.Unlock()
		if err == syscall.EWOULDBLOCK {
			return nil, ErrBusy
		}
		return nil, ErrStorage
	}
	return func() {
		f.Close()
		m.mu.Unlock()
	}, nil
}
