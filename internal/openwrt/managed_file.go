package openwrt

import (
	"errors"
	"os"
	"path/filepath"

	"capybara/internal/atomicfile"
)

var errManagedSync = errors.New("openwrt: managed file published, directory sync pending")

func installManagedFile(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(dir, ".capybara-*")
	if err != nil {
		return err
	}
	if _, err = f.WriteString(content); err == nil {
		err = f.Sync()
	}
	info, statErr := f.Stat()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	// 发布或清理前确认临时路径仍指向刚写入的私有文件.
	if statErr != nil || info.Mode() != 0600 || !sameManagedFile(f.Name(), info) {
		return os.ErrPermission
	}
	// 独占改名在一次操作中切换临时名和正式名. 中断前后文件都只有一个链接.
	if err == nil {
		err = atomicfile.RenameNew(f.Name(), path)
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
