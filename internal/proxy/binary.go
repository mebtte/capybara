package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

type verifiedBinary struct {
	want         release
	dev, ino     uint64
	ctime, mtime unix.Timespec
	size         int64
	mode         uint32
}

// 单次配置保存可涉及多个文件. 只在管理进程的写锁内复用同一个文件的校验结果,
// 避免每次修改单台设备都从闪存读取整个内核. inode, 元数据或内容变化后重新校验.
func (m *Manager) verifyActive(path string, want release) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return ErrStorage
	}
	key := verifiedBinary{want, uint64(st.Dev), st.Ino, st.Ctim, st.Mtim, st.Size, uint32(st.Mode)}
	if key == m.verified {
		return nil
	}
	if err := verifyBinary(path, want); err != nil {
		return err
	}
	m.verified = key
	return nil
}

func verifyBinary(path string, want release) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != want.Size || st.Mode().Perm()&0122 != 0100 {
		return ErrConflict
	}
	f, err := os.Open(path)
	if err != nil {
		return ErrStorage
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ErrStorage
	}
	if hex.EncodeToString(h.Sum(nil)) != want.Digest {
		return ErrConflict
	}
	return nil
}

// 原子改名之前断电时, 硬链接仍占用一份内核. 只清理本次事务登记且指向受管版本的链接.
func (m *Manager) clearPendingLink(key string, from, to Config) error {
	if !keyPattern.MatchString(key) {
		return ErrConflict
	}
	path := m.path(".link-" + key)
	link, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrStorage
	}
	for _, version := range []string{from.Version, to.Version} {
		if version != "" {
			stat, err := os.Lstat(m.versionPath(version))
			if err == nil && stat.Mode().IsRegular() && os.SameFile(link, stat) {
				return discard(path)
			}
		}
	}
	return ErrConflict
}

func (m *Manager) switchBinary(from, to Config, link string) error {
	active := m.path("mihomo")
	info, err := os.Lstat(active)
	if err == nil {
		if !info.Mode().IsRegular() {
			return ErrConflict
		}
		if to.Version != "" {
			if stat, err := os.Lstat(m.versionPath(to.Version)); err == nil && os.SameFile(info, stat) {
				return m.verifyActive(active, to.Kernel.Binary)
			}
		}
		if from.Version == "" || m.verifyActive(active, from.Kernel.Binary) != nil {
			return ErrConflict
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if to.Version == "" {
		return discard(active)
	}
	if err := verifyBinary(m.versionPath(to.Version), to.Kernel.Binary); err != nil {
		return errors.New("请重新安装校验通过的 Mihomo 内核")
	}
	// 活动入口与各版本共享 inode, 切换期间旧进程仍持有原文件.
	temp := m.path(".link-" + link)
	if os.Link(m.versionPath(to.Version), temp) != nil {
		return ErrStorage
	}
	if os.Rename(temp, active) != nil || syncDir(m.root) != nil {
		return ErrStorage
	}
	return nil
}
