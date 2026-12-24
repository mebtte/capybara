package openwrt

import (
	"io"
	"os"
	"syscall"
)

const (
	inspectAsset         = false
	inspectPrivateRecord = true
)

// 受管文件由独占改名原子发布. 读取时统一核对单链接, 权限和完整内容.
func readManagedFile(path string, private bool, limit int64, valid func([]byte) bool) ([]byte, error) {
	f, info, err := openOwnedConfig(path, private)
	if err != nil {
		return nil, err
	}
	defer f.Close()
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
	return data, nil
}

func sameManagedFile(path string, info os.FileInfo) bool {
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() ||
		!current.ModTime().Equal(info.ModTime()) || current.Mode() != info.Mode() {
		return false
	}
	st := current.Sys().(*syscall.Stat_t)
	return st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}
