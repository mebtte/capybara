package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func (f serviceFile) removeSource(path string, source os.FileInfo) error {
	// /proc/self/exe 为已删除的映像附加后缀. 旧版原地迁移则沿用源文件的 inode.
	if path == "" || strings.HasSuffix(path, " (deleted)") || path == f.path || path == f.entry || os.SameFile(source, f.installed) {
		return nil
	}
	if !filepath.IsAbs(path) {
		return os.ErrInvalid
	}
	// 固定父目录, 并核对目录项仍是安装时读取的文件.
	dir, err := os.OpenRoot(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	parent, err := dir.Stat(".")
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	current, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !current.Mode().IsRegular() || !os.SameFile(source, current) || current.Mode() != source.Mode() ||
		current.Size() != source.Size() || !current.ModTime().Equal(source.ModTime()) {
		return nil
	}
	// /tmp 等带 sticky 位的目录中, 当前用户持有的文件也可安全清理.
	uid := uint32(os.Geteuid())
	if parent.Sys().(*syscall.Stat_t).Uid != uid || parent.Mode().Perm()&0022 != 0 &&
		(parent.Mode()&os.ModeSticky == 0 || current.Sys().(*syscall.Stat_t).Uid != uid) {
		return os.ErrPermission
	}
	err = dir.Remove(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
