package openwrt

import (
	"errors"
	"os"
	"path/filepath"

	"capybara/internal/layout"
)

// 返回已有内容. 新增文件时先同步目标再创建系统链接, 重试可以复用已完成的写入.
func (h serviceHook) ensure(content string) (string, error) {
	if err := h.migrate(true); err != nil {
		return "", err
	}
	current, err := h.read()
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return current, err
	}
	if h.target == h.entry {
		return "", installManagedFile(h.entry, content)
	}
	if err := h.prepareDir(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(h.entry), 0755); err != nil {
		return "", err
	}
	content = h.content(content)
	err = installManagedFile(h.target, content)
	if err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if found, err := h.readFrom(h.target); err != nil || found != content {
		return "", os.ErrPermission
	}
	if err := syncConfigDir(filepath.Dir(h.target)); err != nil {
		return "", errors.Join(errManagedSync, err)
	}
	if err := os.Symlink(h.target, h.entry); err != nil && !(os.IsExist(err) && layout.TrustedLink(h.entry, h.target)) {
		return "", err
	}
	if err := syncConfigDir(filepath.Dir(h.entry)); err != nil {
		return "", errors.Join(errManagedSync, err)
	}
	return "", nil
}

// 先撤回系统入口再清理内容. 遇到中断时, 仅回收内容仍匹配且属于当前用户的文件.
func (h serviceHook) remove(content string) error {
	if h.entry != h.target {
		if _, err := os.Lstat(h.entry); err == nil {
			current, err := h.read()
			if err != nil || current != h.content(content) || !layout.TrustedLink(h.entry, h.target) {
				return nil
			}
			if err := os.Remove(h.entry); err != nil {
				return err
			}
			if err := syncConfigDir(filepath.Dir(h.entry)); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	info, err := os.Lstat(h.target)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	current, err := h.readFrom(h.target)
	if err != nil || current != h.content(content) || !sameManagedFile(h.target, info) {
		return nil
	}
	if err := os.Remove(h.target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncConfigDir(filepath.Dir(h.target))
}

// 升级和回滚都在原目录写入并同步临时文件, 发布前再次核对正式文件及待发布文件.
func (h serviceHook) replace(old, next string) error {
	path := h.target
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".capybara-access-*")
	if err != nil {
		return err
	}
	if _, err = f.WriteString(next); err == nil {
		err = f.Sync()
	}
	info, statErr := f.Stat()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if statErr != nil || info.Mode() != 0600 {
		return os.ErrPermission
	}
	if err == nil {
		current, readErr := h.read()
		if readErr != nil || current != old {
			err = os.ErrPermission
		}
	}
	if !sameManagedFile(f.Name(), info) {
		return os.ErrPermission
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	if err := syncConfigDir(dir); err != nil {
		return errors.Join(errManagedSync, err)
	}
	return nil
}
