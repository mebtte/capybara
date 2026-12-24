package layout

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// AssetTarget 只映射独立服务的固定入口. 两个同名热插拔脚本各自保留实体,
// 以便单独校验和撤回. keep.d 清单本身仍由系统从原位置读取.
func AssetTarget(name string) string {
	switch name {
	case "/etc/init.d/capybara-proxy", "/etc/init.d/capybara-dns", "/etc/init.d/capybara-doh":
		return Dir + "/init.d/" + filepath.Base(name)
	case "/etc/hotplug.d/iface/96-capybara-proxy", "/etc/hotplug.d/dhcp/96-capybara-proxy":
		return Hooks + "/" + filepath.Base(filepath.Dir(name)) + "/" + filepath.Base(name)
	}
	return name
}

func regularAsset(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && info.Mode().Perm()&0022 == 0 &&
		stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1
}

// AssetPath 在发布和恢复时选择实际文件. 调用方仍须核对受管脚本的完整内容.
// 旧入口存在时仅允许目标为空或等待交换, 避免覆盖另一份独立文件.
func AssetPath(root, name string) (string, error) {
	root = systemRoot(root)
	entry, target := filepath.Join(root, name), filepath.Join(root, AssetTarget(name))
	if err := checkParents(root, entry); err != nil {
		return "", err
	}
	info, err := os.Lstat(entry)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if entry == target {
		if info != nil && !regularAsset(info) {
			return "", os.ErrPermission
		}
		return entry, nil
	}
	if err := checkParents(root, target); err != nil {
		return "", err
	}
	next, err := os.Lstat(target)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if info != nil && regularAsset(info) {
		if next != nil && !TrustedLink(target, target) {
			return "", os.ErrExist
		}
		return entry, nil
	}
	if info != nil && !TrustedLink(entry, target) || next != nil && !regularAsset(next) {
		return "", os.ErrPermission
	}
	return target, nil
}

// LinkAsset 在服务锁内发布经核对的文件. 对已有脚本原位交换, 新文件先持久化
// 实体再创建入口. 两种操作在任一步中断后都能从文件和链接状态继续.
func LinkAsset(root, name string) error {
	if AssetTarget(name) == name {
		return nil
	}
	root = systemRoot(root)
	entry, target := filepath.Join(root, name), filepath.Join(root, AssetTarget(name))
	path, err := AssetPath(root, name)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !regularAsset(info) {
		return os.ErrPermission
	}
	if path == entry {
		if err := CheckMigration(entry, target); err != nil {
			return err
		}
		if err := makeParents(root, target); err != nil {
			return err
		}
		if err := Migrate(entry, target, info); err != nil {
			return err
		}
	} else if !TrustedLink(entry, target) {
		if err := makeParents(root, entry); err != nil {
			return err
		}
		if err := syncParent(target); err != nil {
			return err
		}
		if err := os.Symlink(target, entry); err != nil {
			return err
		}
	}
	if !TrustedLink(entry, target) {
		return os.ErrPermission
	}
	return errors.Join(syncParent(target), syncParent(entry))
}

func makeParents(root, path string) error {
	parent := filepath.Dir(path)
	if parent == root || parent == path {
		return nil
	}
	if err := makeParents(root, parent); err != nil {
		return err
	}
	return ensureDir(parent)
}

// UnlinkAsset 先撤回确认过的入口, 实体由所属服务按原有内容校验规则清理.
func UnlinkAsset(root, name string) error {
	if AssetTarget(name) == name {
		return nil
	}
	root = systemRoot(root)
	path, err := AssetPath(root, name)
	if err != nil {
		return err
	}
	entry := filepath.Join(root, name)
	if path == entry {
		return nil
	}
	if _, err := os.Lstat(entry); os.IsNotExist(err) {
		return nil
	}
	if !TrustedLink(entry, path) {
		return os.ErrPermission
	}
	if err := os.Remove(entry); err != nil {
		return err
	}
	return syncParent(entry)
}
