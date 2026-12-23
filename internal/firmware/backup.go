package firmware

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"capybara/internal/layout"
	"capybara/internal/openwrt"
)

// 在同一个私有临时目录中合并 sysupgrade -b 原生配置和卡皮巴拉快照.
// 只有完整关闭归档后才将路径交给 sysupgrade -f.
func buildBackup(ctx context.Context, root, dir, native string, snapshot func(context.Context, *os.File) error) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if snapshot == nil {
		return "", os.ErrInvalid
	}
	history, err := backupHistory(root)
	if err != nil {
		return "", err
	}
	db, err := os.CreateTemp(dir, "snapshot-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(db.Name())
	defer db.Close()
	if err := snapshot(ctx, db); err != nil {
		return "", err
	}
	out, err := os.CreateTemp(dir, "config-*.tar.gz")
	if err != nil {
		return "", err
	}
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	// 路由器依次解包. 在体积较大的程序之前还原网络和登录配置.
	err = copyNative(ctx, tw, root, native, history)
	if err == nil {
		err = addInstallation(ctx, tw, root, db)
	}
	if err == nil {
		err = history.write(ctx, tw, root)
	}
	if err == nil {
		err = checkSyncPending(root)
	}
	if err := errors.Join(err, tw.Close(), gz.Close(), out.Close(), ctx.Err()); err != nil {
		return "", err
	}
	return out.Name(), nil
}

// 用户可能已在 sysupgrade.conf 登记程序和数据库, 这些文件采用同一次快照.
func replacedBySnapshot(name string) bool {
	switch name {
	case layout.Program, layout.Bin, layout.Init, layout.Script, layout.Data, layout.DataLink, proxyConfig,
		"/etc/rc.d/S95capybara", "/etc/rc.d/K10capybara":
		return true
	}
	for _, dir := range []string{layout.Data, layout.DataLink} {
		base, ok := strings.CutPrefix(name, dir+"/")
		if !ok {
			continue
		}
		switch base {
		case "capybara.db", "capybara.db-journal", "capybara.db-shm", "capybara.db-wal":
			return true
		}
		return taskData.MatchString(base) || webDAVData(base)
	}
	return dnsData(name) || cronTemp.MatchString(name) || slices.Contains(syncJournals, name)
}

func copyNative(ctx context.Context, dst *tar.Writer, root, native string, history historyFiles) error {
	f, err := os.Open(native)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	// 原生清单可能先恢复代理二进制或脚本. 在解包其内容前创建私有目录.
	for _, item := range []struct{ dir, config string }{{proxyDir, proxyConfig}, {dnsDir, dnsConfig}} {
		if history[item.config] == nil {
			continue
		}
		if err := dst.WriteHeader(&tar.Header{Name: item.dir[1:] + "/", Typeflag: tar.TypeDir, Mode: 0700}); err != nil {
			return err
		}
	}
	src := tar.NewReader(gz)
	entries := make(map[string]string)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := src.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		// OpenWrt 的备份项可带前导斜杠. 统一成相对路由器根目录的路径.
		h.Name = strings.TrimLeft(h.Name, "/")
		if !filepath.IsLocal(h.Name) {
			return os.ErrInvalid
		}
		h.Name = filepath.Clean(h.Name)
		if replacedBySnapshot("/"+h.Name) || history.contains("/"+h.Name) {
			continue
		}
		if err := dst.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(dst, src); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg && h.Size > 0 || h.Typeflag == tar.TypeSymlink {
			entries["/"+h.Name] = h.Linkname
		}
	}
	// 读取 tar 补零及 gzip 校验尾部, 截断的原生备份必须中止升级.
	tail, err := io.ReadAll(io.LimitReader(gz, (64<<10)+1))
	if err != nil || len(tail) > 64<<10 || len(bytes.Trim(tail, "\x00")) != 0 {
		return os.ErrInvalid
	}
	return checkNative(root, entries)
}

func checkNative(root string, entries map[string]string) error {
	for _, name := range []string{"/etc/config/network", "/etc/shadow"} {
		if target, ok := entries[name]; !ok || target != "" {
			return os.ErrInvalid
		}
	}
	// DoH, 管理入口, WiFi 统计和限速脚本已由 keep.d 登记. 新布局还需同时保留链接指向的文件.
	for _, group := range [][]string{openwrt.DoHAssetPaths, openwrt.AccessAssetPaths, openwrt.WiFiMeterAssetPaths, {openwrt.LimitHookPath, openwrt.LimitKeepPath}} {
		for _, name := range group {
			if _, err := os.Lstat(filepath.Join(root, name)); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			target, ok := entries[name]
			if !ok {
				return os.ErrInvalid
			}
			if target != "" {
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(name), target)
				}
				if link, ok := entries[target]; !ok || link != "" {
					return os.ErrInvalid
				}
			}
		}
	}
	return nil
}
