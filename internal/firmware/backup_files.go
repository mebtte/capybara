package firmware

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"capybara/internal/layout"
)

func addInstallation(ctx context.Context, dst *tar.Writer, root string, db *os.File) error {
	data, err := layout.DataDir(root)
	if err != nil {
		return err
	}
	info, err := os.Lstat(data)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return os.ErrPermission
	}
	if err := checkPendingFiles(data); err != nil {
		return err
	}
	// sysupgrade 默认只收集文件和链接. 显式写入私有目录, 使首次启动能通过权限校验.
	name := layout.DataLink
	if data == filepath.Join(root, layout.Data) {
		name = layout.Data
		if err := backupLink(dst, layout.DataLink, layout.Data); err != nil {
			return err
		}
	}
	if err := dst.WriteHeader(&tar.Header{Name: name[1:] + "/", Typeflag: tar.TypeDir, Mode: 0700}); err != nil {
		return err
	}
	if err := backupFile(dst, db, name+"/capybara.db", 0600); err != nil {
		return err
	}
	if err := backupTaskRuns(ctx, dst, data, name, filepath.Dir(db.Name())); err != nil {
		return err
	}
	if err := backupProgram(dst, root, layout.Bin, layout.Program); err != nil {
		return err
	}
	if err := backupProgram(dst, root, layout.Init, layout.Script); err != nil {
		return err
	}
	for _, name := range []string{"/etc/rc.d/S95capybara", "/etc/rc.d/K10capybara"} {
		entry := filepath.Join(root, name)
		if !layout.TrustedLink(entry, "../init.d/capybara") && !layout.TrustedLink(entry, layout.Init) {
			return os.ErrPermission
		}
		if err := backupLink(dst, name, "../init.d/capybara"); err != nil {
			return err
		}
	}
	return nil
}

// 系统页展示最近一次恢复状态. 备份时再核对磁盘, 让新出现的记录留在原系统处理.
func checkPendingFiles(data string) error {
	entries, err := os.ReadDir(data)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "capybara.db.capybara-update-") && strings.HasSuffix(name, ".owner") {
			return os.ErrInvalid
		}
		if name == "wifi-pending" {
			if !entry.IsDir() {
				return os.ErrPermission
			}
			files, err := os.ReadDir(filepath.Join(data, name))
			if err != nil {
				return err
			}
			for _, file := range files {
				if strings.HasSuffix(file.Name(), ".json") {
					return os.ErrInvalid
				}
			}
		}
	}
	return nil
}

// 旧版入口是普通文件, 新版仅接受安装器创建的固定目标.
func backupProgram(dst *tar.Writer, root, name, target string) error {
	entry := filepath.Join(root, name)
	if layout.TrustedLink(entry, filepath.Join(root, target)) {
		if err := backupLink(dst, name, target); err != nil {
			return err
		}
		name = target
	}
	file := filepath.Join(root, name)
	for dir := filepath.Dir(file); dir != root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if !layout.TrustedDir(dir) {
			return os.ErrPermission
		}
	}
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return backupFile(dst, f, name, 0755)
}

func backupLink(dst *tar.Writer, name, target string) error {
	return dst.WriteHeader(&tar.Header{
		Name: strings.TrimPrefix(name, "/"), Linkname: target, Typeflag: tar.TypeSymlink, Mode: 0777,
	})
}

func backupFile(dst *tar.Writer, f *os.File, name string, mode os.FileMode) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if info.Mode() != mode || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || info.Size() <= 0 {
		return os.ErrPermission
	}
	h := &tar.Header{Name: name[1:], Typeflag: tar.TypeReg, Mode: int64(mode), Size: info.Size(), ModTime: info.ModTime()}
	if err := dst.WriteHeader(h); err != nil {
		return err
	}
	_, err = io.CopyN(dst, io.NewSectionReader(f, 0, info.Size()), info.Size())
	return err
}
