package layout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// LegacyService 返回已发布版本中独立服务的安装位置.
func LegacyService(name string) string {
	switch name {
	case Proxy:
		return LegacyProxy
	case DNS:
		return LegacyDNS
	case DoH:
		return LegacyDoH
	}
	return ""
}

func systemRoot(root string) string {
	if root == "" {
		return "/"
	}
	return filepath.Clean(root)
}

// 逐级检查既有父目录. 允许按需部署的服务尚未创建目录.
func checkParents(root, path string) error {
	for dir := filepath.Dir(path); dir != root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		// 非特权进程也可以检查 root 持有的系统父目录, 服务实体仍须归当前用户所有.
		uid := info.Sys().(*syscall.Stat_t).Uid
		if !info.IsDir() || info.Mode().Perm()&0022 != 0 || uid != 0 && uid != uint32(os.Geteuid()) {
			return fmt.Errorf("%s: %w", dir, os.ErrPermission)
		}
	}
	return nil
}

func serviceEntry(path, target string, private bool) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.IsDir() && TrustedDir(path) && (!private || info.Mode().Perm() == 0700) || TrustedLink(path, target) {
		return info, nil
	}
	return nil, fmt.Errorf("%s: %w", path, os.ErrPermission)
}

// CheckService 在面板和独立 cron 进程访问服务前核对布局. 仍有旧目录或
// 迁移中断时暂停读写, 防止空目录被当作新的同步基线.
func CheckService(root, name string) error {
	return serviceLayout(root, name, false)
}

// PrepareService 只迁移已经存在的目录. 自指链接是交换前的持久化标记,
// 原目录与其原子交换后, 旧进程仍能通过原路径读取同一份文件和锁.
func PrepareService(root, name string) error {
	return serviceLayout(root, name, true)
}

func serviceLayout(root, name string, apply bool) error {
	legacy := LegacyService(name)
	if legacy == "" {
		return os.ErrInvalid
	}
	root = systemRoot(root)
	entry, target := filepath.Join(root, legacy), filepath.Join(root, name)
	if err := checkParents(root, target); err != nil {
		return err
	}
	old, err := serviceEntry(entry, target, name != DoH)
	if err != nil {
		return err
	}
	next, err := serviceEntry(target, target, name != DoH)
	if err != nil {
		return err
	}
	move, ready := old != nil && old.IsDir(), next != nil && next.IsDir()
	switch {
	case move && ready:
		return fmt.Errorf("%s 和 %s 同时存在: %w", entry, target, os.ErrExist)
	case move && apply:
		if err := CheckMigration(entry, target); err != nil {
			return err
		}
		if err := ensureDir(filepath.Dir(target)); err != nil {
			return err
		}
		if err := Migrate(entry, target, old); err != nil {
			return err
		}
		return CheckService(root, name)
	case move || !ready && (old != nil || next != nil):
		return fmt.Errorf("请核对服务目录 %s 和 %s: %w", entry, target, os.ErrPermission)
	case apply && old != nil:
		// 交换后任一侧目录同步中断, 下一轮继续确认.
		return errors.Join(syncParent(target), syncParent(entry))
	}
	return nil
}

func ensureDir(dir string) error {
	if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	if !TrustedDir(dir) {
		return os.ErrPermission
	}
	return syncParent(dir)
}

// 旧代理的转发器按原绝对路径读取 DoH. 升级后首次配置 DoH 时也保留该入口.
func EnsureLegacyDoH(root string) error {
	root = systemRoot(root)
	if _, err := os.Lstat(filepath.Join(root, LegacyProxy)); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := CheckService(root, DoH); err != nil {
		return err
	}
	entry, target := filepath.Join(root, LegacyDoH), filepath.Join(root, DoH)
	if !TrustedDir(target) {
		return os.ErrPermission
	}
	if !TrustedLink(entry, target) {
		if err := os.Symlink(target, entry); err != nil {
			return err
		}
	}
	return syncParent(entry)
}
