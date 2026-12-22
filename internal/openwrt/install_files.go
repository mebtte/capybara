package openwrt

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/atomicfile"
)

var errScriptContent = errors.New("请核对启动脚本内容")

// 早期端口注释版和省略 4 行说明的手动安装版. 按原始字节核验并保留原件.
var legacyScriptDigests = map[int64]string{
	791: "2fb77b4b9754e4423dc186c6719bfba97eb9bc2f146745fe9047b32659946a4c",
	477: "0b8b242ce829ba1aceaef9f1386065fc032b660b2cfa49d3c40b5f595d0a8e95",
}

type installAsset struct {
	path      string
	data      io.ReaderAt
	size      int64
	digest    [sha256.Size]byte
	installed os.FileInfo
	isScript  bool
}

func installDigest(data io.ReaderAt, size int64) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	h := sha256.New()
	_, err := io.CopyN(h, io.NewSectionReader(data, 0, size), size)
	h.Sum(digest[:0])
	return digest, err
}

func (a *installAsset) prepare() error {
	sum, err := installDigest(a.data, a.size)
	if err != nil {
		return err
	}
	a.digest = sum
	err = a.verify()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (a *installAsset) verify() error {
	// 内容校验后绑定已打开的文件. 后续服务操作前再确认身份, 权限和修改时间.
	if a.installed != nil {
		if !sameManagedFile(a.path, a.installed, 1) {
			return fmt.Errorf("安装期间文件已变化, 请核对 %s", a.path)
		}
		return nil
	}
	f, err := openConfigFile(a.path, false)
	if err != nil {
		return fmt.Errorf("请核对 %s: %w", a.path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode() != 0755 {
		return fmt.Errorf("请核对已有文件 %s 的权限 (0755)", a.path)
	}
	match, err := a.matchesInstalled(f, info.Size())
	if err != nil {
		return err
	}
	if !sameManagedFile(a.path, info, 1) {
		return fmt.Errorf("安装期间文件已变化, 请核对 %s", a.path)
	}
	if !match {
		if a.isScript {
			return fmt.Errorf("%w: %s", errScriptContent, a.path)
		}
		return fmt.Errorf("请核对已有文件 %s 的内容", a.path)
	}
	a.installed = info
	return nil
}

func (a installAsset) matchesInstalled(f *os.File, size int64) (bool, error) {
	var legacy string
	if a.isScript {
		legacy = legacyScriptDigests[size]
	}
	if size != a.size && legacy == "" {
		return false, nil
	}
	// 读取故障交给恢复调度器重试, 完整读取后才判定内容冲突.
	sum, err := installDigest(f, size)
	if err != nil {
		return false, err
	}
	return size == a.size && sum == a.digest || legacy != "" && fmt.Sprintf("%x", sum) == legacy, nil
}

// 已写入的部分也需要与本次安装来源逐字节一致.
func (a installAsset) matches(f *os.File, size int64) bool {
	want := a.digest
	if size < a.size {
		var err error
		if want, err = installDigest(a.data, size); err != nil {
			return false
		}
	}
	sum, err := installDigest(f, size)
	return err == nil && sum == want
}

func (a installAsset) pending() string {
	return filepath.Join(filepath.Dir(a.path), fmt.Sprintf(".capybara-install-%x.pending", a.digest))
}

func (a *installAsset) publish() error {
	dir := filepath.Dir(a.path)
	if a.installed == nil {
		// 文件名记录待安装内容的摘要. 先持久化目录项, 再流式复制程序.
		// 断电后可以从已核实的偏移继续, 发布时原子移走恢复记录.
		tmp := a.pending()
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
		if err != nil {
			return err
		}
		err = errors.Join(a.stage(f), f.Close())
		if err != nil {
			return fmt.Errorf("写入 %s 失败: %w", a.path, err)
		}
		if err := atomicfile.RenameNew(tmp, a.path); err != nil {
			return err
		}
	}
	if err := syncConfigDir(dir); err != nil {
		return err
	}
	return a.verify()
}

func (a installAsset) stage(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	n := info.Size()
	if !sameManagedFile(f.Name(), info, 1) || n > a.size || info.Mode() != 0600 && !(info.Mode() == 0755 && n == a.size) {
		return os.ErrPermission
	}
	if n > 0 && !a.matches(f, n) {
		return fmt.Errorf("请核对安装临时文件 %s", f.Name())
	}
	if err := syncConfigDir(filepath.Dir(f.Name())); err != nil {
		return err
	}
	if _, err := io.CopyN(io.NewOffsetWriter(f, n), io.NewSectionReader(a.data, n, a.size-n), a.size-n); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if !a.matches(f, a.size) {
		return fmt.Errorf("安装临时文件校验失败: %s", f.Name())
	}
	if err := f.Chmod(0755); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	info, err = f.Stat()
	if err != nil || info.Size() != a.size || info.Mode() != 0755 || !sameManagedFile(f.Name(), info, 1) {
		return os.ErrPermission
	}
	return nil
}
