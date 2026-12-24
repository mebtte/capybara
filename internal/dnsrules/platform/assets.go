// Package platform 部署一份独立于代理和管理进程的 DNS 转发服务.
package platform

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"capybara/internal/atomicfile"
	"capybara/internal/layout"
)

//go:embed service
var template string

const (
	service      = "/etc/init.d/capybara-dns"
	start        = "/etc/rc.d/S97capybara-dns"
	stop         = "/etc/rc.d/K11capybara-dns"
	keep         = "/lib/upgrade/keep.d/capybara-dns-runtime"
	legacyBackup = layout.LegacyDNS + "/\n" + service + "\n" + start + "\n" + stop + "\n" + keep + "\n"
)

// AssetPaths 让固件升级同时核对系统入口, 开机链接和独立脚本实体.
var AssetPaths = []string{service, layout.AssetTarget(service), start, stop, keep}

// 旧转发进程可能继续通过原目录读取规则, 对应链接与实际目录一起保留.
var backup = layout.DNS + "/\n" + layout.LegacyDNS + "\n" + strings.Join(AssetPaths, "\n") + "\n"

// ErrConflict 表示受管资源已有外部改动, 恢复前需管理员核对.
var ErrConflict = errors.New("请核对已有 DNS 规则服务, 程序文件和开机链接")

func script(root, digest string) []byte {
	return []byte(strings.NewReplacer("@root@", root, "@digest@", digest).Replace(template))
}

func digestOf(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// 仅由完全匹配模板的入口指定要执行的二进制. 旧版本在切换完成前保留.
func installed(data []byte) (string, error) {
	if data == nil {
		return "", nil
	}
	before, _, _ := strings.Cut(template, "@digest@")
	for _, root := range []string{layout.DNS, layout.LegacyDNS} {
		offset := len(strings.ReplaceAll(before, "@root@", root))
		if len(data) < offset+64 {
			continue
		}
		digest := string(data[offset : offset+64])
		if _, err := hex.DecodeString(digest); err == nil && bytes.Equal(data, script(root, digest)) {
			return digest, nil
		}
	}
	return "", ErrConflict
}

func read(path string, mode os.FileMode) ([]byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || info.Mode() != mode || info.Size() > 16<<20 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, ErrConflict
	}
	return os.ReadFile(path)
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// 入口最后发布. 部署中断后按文件摘要和原入口继续, 保护管理员改动.
func publish(path string, mode os.FileMode, old, next []byte) error {
	dir := filepath.Dir(path)
	if !layout.TrustedDir(dir) {
		return ErrConflict
	}
	current, err := read(path, mode)
	if err != nil {
		return err
	}
	if bytes.Equal(current, next) {
		return nil
	}
	if (current == nil) != (old == nil) || !bytes.Equal(current, old) {
		return ErrConflict
	}
	f, err := os.CreateTemp(dir, ".dns-service-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(next); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err != nil || e != nil {
		return errors.Join(err, e)
	}
	if old == nil {
		err = atomicfile.RenameNew(f.Name(), path)
	} else {
		if actual, e := read(path, mode); e != nil || !bytes.Equal(actual, old) {
			return ErrConflict
		}
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return err
	}
	return syncDir(dir)
}

func (p platform) links() (int, error) {
	matches, err := filepath.Glob(p.path("/etc/rc.d/[SK]??capybara-dns"))
	if err != nil {
		return 0, err
	}
	for _, link := range matches {
		dst, err := os.Readlink(link)
		if err != nil || dst != "../init.d/capybara-dns" || link != p.path(start) && link != p.path(stop) {
			return 0, ErrConflict
		}
	}
	return len(matches), nil
}
