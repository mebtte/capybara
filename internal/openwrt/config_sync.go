package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func syncConfigDir(path string) error {
	d, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func openConfigFile(path string, private bool) (*os.File, error) {
	f, _, err := openOwnedConfig(path, private)
	return f, err
}

// 始终在已打开的描述符上检查类型, 链接数, 属主和权限.
func openOwnedConfig(path string, private bool) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil {
		st := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) ||
			info.Mode().Perm()&0022 != 0 || private && info.Mode() != 0600 {
			err = os.ErrPermission
		}
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// 对 UCI 提交后的正式文件和目录分别同步, 保证各阶段的持久化顺序.
func syncUCIConfig(dir string, packages ...string) error {
	for _, pkg := range packages {
		switch pkg {
		case "system", "network", "dhcp", "firewall", "wireless", "capybara":
		default:
			return os.ErrInvalid
		}
		f, err := openConfigFile(filepath.Join(dir, pkg), false)
		if err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	return syncConfigDir(dir)
}
