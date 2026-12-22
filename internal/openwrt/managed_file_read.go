package openwrt

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type managedRead uint8

const (
	inspectAsset managedRead = iota
	recoverAsset
	recoverPrivateRecord
	inspectPrivateRecord
)

// 仅在受管文件内容完整且仍有一个正式链接时交给调用方. 状态查询保持只读.
func readManagedFile(path string, mode managedRead, limit int64, valid func([]byte) bool) ([]byte, error) {
	f, info, err := openOwnedConfig(path, mode == recoverPrivateRecord || mode == inspectPrivateRecord)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	links := info.Sys().(*syscall.Stat_t).Nlink
	if links != 1 && (mode == inspectAsset || mode == inspectPrivateRecord || links != 2 || info.Mode() != 0600) {
		return nil, os.ErrPermission
	}
	if info.Size() > limit {
		return nil, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() || !valid(data) {
		return nil, os.ErrInvalid
	}
	if links == 2 {
		if err := recoverManagedLink(path, info); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// 旧版在创建正式硬链接后可能中断. 仅清理同一受保护目录中, 与已验证文件
// 共享 inode 且符合旧版 CreateTemp 十进制命名的唯一临时链接.
func recoverManagedLink(path string, info os.FileInfo) error {
	dir := filepath.Dir(path)
	parent, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !parent.IsDir() || parent.Mode().Perm()&0022 != 0 || parent.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return os.ErrPermission
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		tail, ok := strings.CutPrefix(entry.Name(), ".capybara-")
		if !ok || entry.Name() == filepath.Base(path) {
			continue
		}
		id, err := strconv.ParseUint(tail, 10, 32)
		if err != nil || strconv.FormatUint(id, 10) != tail {
			continue
		}
		tmp := filepath.Join(dir, entry.Name())
		link, err := os.Lstat(tmp)
		if err != nil || !os.SameFile(info, link) {
			continue
		}
		// 清理前重新核对两个路径, 确认仍指向刚才验证过内容的文件.
		if !sameManagedFile(path, info, 2) || !sameManagedFile(tmp, info, 2) {
			return os.ErrPermission
		}
		if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := syncConfigDir(dir); err != nil {
			return err
		}
		if sameManagedFile(path, info, 1) {
			return nil
		}
		break
	}
	return os.ErrPermission
}

func sameManagedFile(path string, info os.FileInfo, links uint64) bool {
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() ||
		!current.ModTime().Equal(info.ModTime()) || current.Mode() != info.Mode() {
		return false
	}
	st := current.Sys().(*syscall.Stat_t)
	return st.Uid == uint32(os.Geteuid()) && uint64(st.Nlink) == links
}
