package proxy

import (
	"os"
	"syscall"
)

// 面板与独立 cron 执行器共用代理目录锁. 配置和事务文件会通过改名替换.
func (m *Manager) lock() (func(), error) {
	if !m.mu.TryLock() {
		return nil, ErrBusy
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
