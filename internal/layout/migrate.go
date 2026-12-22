package layout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var ErrExchangeUnsupported = errors.New("文件系统需要支持原子交换")

// 只信任当前用户创建, 且直接指向预定文件的独立链接.
func TrustedLink(path, target string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) ||
		info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return false
	}
	link, err := os.Readlink(path)
	return err == nil && link == target
}

// 停止旧服务前先核对两个目录所在的文件系统. 新目录按最近的已有父目录判断.
func CheckMigration(entry, target string) error {
	from, err := os.Stat(filepath.Dir(entry))
	if err != nil {
		return err
	}
	for parent := filepath.Dir(target); ; parent = filepath.Dir(parent) {
		to, err := os.Stat(parent)
		if os.IsNotExist(err) && parent != filepath.Dir(parent) {
			continue
		}
		if err != nil {
			return err
		}
		if from.Sys().(*syscall.Stat_t).Dev != to.Sys().(*syscall.Stat_t).Dev {
			return fmt.Errorf("迁移 %s 和 %s 需要同一文件系统: %w", entry, target, syscall.EXDEV)
		}
		return nil
	}
}

// Migrate 将入口与预先落盘的自指链接原子交换, 保留原文件及其 inode.
// 中断后原入口仍可访问, 下一次按实际文件和链接判断已完成的步骤.
func Migrate(entry, target string, original os.FileInfo) error {
	if err := os.Symlink(target, target); err != nil && !os.IsExist(err) {
		return err
	}
	if err := syncParent(target); err != nil {
		return err
	}
	info, err := os.Lstat(entry)
	if err != nil {
		return err
	}
	if !os.SameFile(info, original) || info.Mode() != original.Mode() ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || !TrustedLink(target, target) {
		return fmt.Errorf("请核对迁移入口 %s 和目标 %s", entry, target)
	}
	if !info.IsDir() && (info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() != original.Size() ||
		!info.ModTime().Equal(original.ModTime())) {
		return fmt.Errorf("迁移期间文件已变化, 请核对 %s", entry)
	}
	if err := Exchange(entry, target); err != nil {
		// 只有交换操作本身返回这些错误时才提示核对文件系统能力.
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EOPNOTSUPP) {
			err = fmt.Errorf("%w: %w", ErrExchangeUnsupported, err)
		}
		return fmt.Errorf("迁移 %s 至 %s: %w", entry, target, err)
	}
	return errors.Join(syncParent(target), syncParent(entry))
}

func syncParent(path string) error {
	d, err := os.OpenFile(filepath.Dir(path), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
