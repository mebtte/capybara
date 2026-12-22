package proxy

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var ErrPackage = errors.New("内核校验失败, 请使用下载链接对应的原始 .gz 文件")

func (m *Manager) versionPath(version string) string { return m.path("mihomo-" + version) }

// 安装准备失败时只清理本次创建的内核. 日志落盘前确认新增文件名可用.
func (m *Manager) checkInstallPaths(c Config, target string) error {
	if c.Version == "" {
		if _, err := os.Lstat(m.path("mihomo")); !errors.Is(err, fs.ErrNotExist) {
			return ErrConflict
		}
	}
	if c.Version != target && c.Previous != target {
		if _, err := os.Lstat(m.versionPath(target)); !errors.Is(err, fs.ErrNotExist) {
			return ErrConflict
		}
	}
	return nil
}

// 单独标记写盘失败, 以便区分 gzip 数据错误和暂存目录故障.
type kernelWriter struct{ dst io.Writer }

func (w kernelWriter) Write(data []byte) (int, error) {
	n, err := w.dst.Write(data)
	if err != nil || n != len(data) {
		return n, ErrStorage
	}
	return n, nil
}

// 首次获取新版时先匹配官方压缩包的长度与 SHA-256, 再记录解压出的程序摘要.
// 内置版本与重装包另有已知的程序摘要, 也须完全匹配.
func (p *kernelPackage) unpack(input io.Reader, out io.Writer) error {
	compressed, plain := sha256.New(), sha256.New()
	src := &io.LimitedReader{R: input, N: p.Archive.Size + 1}
	gz, err := gzip.NewReader(io.TeeReader(src, compressed))
	if err != nil {
		return ErrPackage
	}
	defer gz.Close()
	limit := p.Binary.Size
	if limit == 0 {
		limit = maxKernelSize
	}
	n, err := io.Copy(io.MultiWriter(kernelWriter{out}, plain), io.LimitReader(gz, limit+1))
	if errors.Is(err, ErrStorage) {
		return ErrStorage
	}
	if err != nil || n == 0 || n > limit || src.N != 1 || hex.EncodeToString(compressed.Sum(nil)) != p.Archive.Digest {
		return ErrPackage
	}
	binary := release{n, hex.EncodeToString(plain.Sum(nil))}
	if p.Binary != (release{}) && binary != p.Binary {
		return ErrPackage
	}
	p.Binary = binary
	return nil
}

// 只写准备日志中登记的临时文件. 提交阶段保存完整校验信息后再发布到版本路径.
func (m *Manager) stage(ctx context.Context, c *Config, input io.Reader, report func(Progress), tmp string) (bool, error) {
	pkg := c.Kernel
	if err := verifyBinary(m.versionPath(c.Version), pkg.Binary); err == nil {
		if input == nil {
			return false, nil
		}
		return false, pkg.unpack(input, io.Discard)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	var st unix.Statfs_t
	if unix.Statfs(m.root, &st) != nil {
		return false, ErrStorage
	}
	// 新版程序大小在解压后才能确定. 限制写入量, 为应用设置和回滚保留空间.
	free := uint64(st.Bavail) * uint64(st.Bsize)
	if free <= uint64(pkg.Binary.Size)+(4<<20) {
		return false, errKernelSpace
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, ErrStorage
	}
	defer f.Close()
	out := &stagingWriter{file: f, left: free - (4 << 20)}
	if input == nil {
		report(Progress{Message: "正在连接 Mihomo 官方下载地址"})
		err = pkg.download(ctx, m.client, c.Version, out, report)
	} else {
		report(Progress{Message: "正在校验上传的内核"})
		err = pkg.unpack(input, out)
	}
	if out.full {
		return false, errKernelSpace
	}
	if err != nil {
		return false, err
	}
	if f.Chmod(0700) != nil || f.Sync() != nil || f.Close() != nil {
		return false, ErrStorage
	}
	report(Progress{Message: "正在核对 Mihomo 内核版本"})
	if err := verifyBinary(tmp, pkg.Binary); err != nil {
		return false, err
	}
	if err := m.inspect(ctx, tmp, c.Version); err != nil {
		return false, err
	}
	return true, nil
}

// 仅在压缩包和暂存文件校验后执行版本查询. 代理停用时也能核对版本和运行平台.
func inspectKernel(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "-v").Output()
	fields := strings.Fields(string(out))
	if err != nil || len(fields) < 5 || fields[0] != "Mihomo" || fields[2] != version || fields[3] != "linux" || fields[4] != "arm64" {
		return errors.New("Mihomo 内核版本或运行平台核验失败, 请核对安装包后重试")
	}
	return nil
}

var errKernelSpace = errors.New("代理安装目录可用空间不足, 请清理空间后重试")

type stagingWriter struct {
	file *os.File
	left uint64
	full bool
}

func (w *stagingWriter) Write(buf []byte) (int, error) {
	if uint64(len(buf)) > w.left {
		w.full = true
		return 0, errKernelSpace
	}
	w.left -= uint64(len(buf))
	return w.file.Write(buf)
}
