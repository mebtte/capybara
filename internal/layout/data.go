package layout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var ErrDataConflict = errors.New("原数据目录和目标数据目录同时存在")

// 数据目录仅接受属主私有目录或指向预定目标的绝对链接.
func dataEntry(path, target string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) {
		if info.IsDir() && info.Mode().Perm() == 0700 {
			return info, nil
		}
		if TrustedLink(path, target) {
			return info, nil
		}
	}
	return nil, fmt.Errorf("请核对数据目录 %s 的类型, 链接目标和权限: %w", path, os.ErrPermission)
}

// DataDir 让数据库与 WiFi 恢复记录共用真实目录. 旧版目录沿用原路径,
// 新版必须核对固定链接和上级目录, 保护缺失链接后的已有数据.
func DataDir(root string) (string, error) {
	link, target := filepath.Join(root, DataLink), filepath.Join(root, Data)
	etc := filepath.Dir(link)
	if _, err := os.Lstat(etc); !os.IsNotExist(err) && !TrustedDir(etc) {
		return "", os.ErrPermission
	}
	old, err := dataEntry(link, target)
	if err != nil {
		return "", err
	}
	if old != nil && old.IsDir() {
		return link, nil
	}
	next, err := dataEntry(target, target)
	if err != nil {
		return "", err
	}
	if old == nil && next == nil {
		return link, nil
	}
	if old != nil && next != nil && next.IsDir() &&
		TrustedDir(filepath.Join(root, "/opt")) && TrustedDir(filepath.Join(root, Dir)) {
		return target, nil
	}
	return "", fmt.Errorf("请核对数据目录 %s 和 %s: %w", link, target, os.ErrPermission)
}

// PrepareData 在安装锁内预检或提交目录迁移. 整个目录与链接一次交换,
// 数据库, SQLite 日志, 更新快照和 WiFi 记录始终指向同一批文件.
func PrepareData(root string, apply bool) error {
	link, target := filepath.Join(root, DataLink), filepath.Join(root, Data)
	for _, dir := range []string{filepath.Dir(link), filepath.Join(root, "/opt"), filepath.Dir(target)} {
		if !apply {
			if _, err := os.Lstat(dir); os.IsNotExist(err) {
				continue
			}
		}
		if !TrustedDir(dir) {
			return fmt.Errorf("请核对目录 %s 的属主和权限: %w", dir, os.ErrPermission)
		}
	}
	old, err := dataEntry(link, target)
	if err != nil {
		return err
	}
	next, err := dataEntry(target, target)
	if err != nil {
		return err
	}
	move := old != nil && old.IsDir()
	linked := old != nil && !move
	ready := next != nil && next.IsDir()
	staged := next != nil && !ready
	// 原目录和新目录同时存在时保留双方. 正常链接须指向已创建的数据目录.
	if move && ready {
		return fmt.Errorf("%w: %s 和 %s", ErrDataConflict, link, target)
	}
	if linked && !ready || staged && !move {
		return fmt.Errorf("请核对数据目录 %s 和 %s 的迁移状态", link, target)
	}
	if move {
		if err := CheckMigration(link, target); err != nil {
			return err
		}
	}
	if !apply {
		return nil
	}
	switch {
	case move:
		if err := Migrate(link, target, old); err != nil {
			return err
		}
	case old == nil:
		if next == nil {
			if err := os.Mkdir(target, 0700); err != nil {
				return err
			}
		}
		if err := syncParent(target); err != nil {
			return err
		}
		if err := os.Symlink(target, link); err != nil {
			return err
		}
	}
	if err := errors.Join(syncParent(target), syncParent(link)); err != nil {
		return err
	}
	dir, err := DataDir(root)
	if err != nil {
		return err
	}
	if dir != target {
		return os.ErrPermission
	}
	return nil
}
