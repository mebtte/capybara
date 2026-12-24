package firmware

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"

	"capybara/internal/dnsrules/platform"
	"capybara/internal/layout"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

var serviceDirs = [...]string{layout.Proxy, layout.DNS, layout.DoH}

// keep.d 或管理员的清单可能同时登记兼容入口和实际目录.
// 原生清单中的旧路径由已核对的链接替代, 避免重复解包到同一目录.
func serviceDirEntry(name string) bool {
	for _, dir := range serviceDirs {
		old := layout.LegacyService(dir)
		if name == dir || name == old || strings.HasPrefix(name, old+"/") {
			return true
		}
	}
	return false
}

// 在二进制和配置解包前恢复实际目录的权限, 包括仅启用统计的 DNS 目录.
// 旧转发器可能早于面板启动, 其兼容入口也必须随系统配置一起恢复.
func backupServiceDirs(dst *tar.Writer, root string) error {
	for _, dir := range serviceDirs {
		if err := layout.CheckService(root, dir); err != nil {
			return err
		}
		path := filepath.Join(root, dir)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := dst.WriteHeader(&tar.Header{Name: dir[1:] + "/", Typeflag: tar.TypeDir, Mode: int64(info.Mode().Perm())}); err != nil {
			return err
		}
		legacy := layout.LegacyService(dir)
		if layout.TrustedLink(filepath.Join(root, legacy), path) {
			if err := backupLink(dst, legacy, dir); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkNative(root string, entries map[string]string) error {
	for _, name := range []string{"/etc/config/network", "/etc/shadow"} {
		if target, ok := entries[name]; !ok || target != "" {
			return os.ErrInvalid
		}
	}
	groups := [][]string{
		openwrt.DoHAssetPaths, platform.AssetPaths, proxy.AssetPaths, openwrt.AccessAssetPaths,
		openwrt.WiFiMeterAssetPaths, {openwrt.LimitHookPath, openwrt.LimitKeepPath},
	}
	for _, group := range groups {
		for _, name := range group {
			info, err := os.Lstat(filepath.Join(root, name))
			if os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			if (info.Mode()&os.ModeSymlink != 0) != (entries[name] != "") || !completeAsset(entries, name) {
				return os.ErrInvalid
			}
		}
	}
	// 迁移在目录交换和更新 keep.d 之间中断时, 原生清单可能仍只登记旧路径.
	// 核对所有已部署的内核和转发器, 防止仅还原脚本却丢失启动程序.
	for _, dir := range []string{layout.Proxy, layout.DNS} {
		files, err := os.ReadDir(filepath.Join(root, dir))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, file := range files {
			name := file.Name()
			binary := dir == layout.DNS && strings.HasPrefix(name, "relay-") ||
				dir == layout.Proxy && (name == "mihomo" || strings.HasPrefix(name, "mihomo-") || strings.HasPrefix(name, "dnsrelay-"))
			if binary && !completeAsset(entries, filepath.Join(dir, name)) {
				return os.ErrInvalid
			}
		}
	}
	return nil
}

// procd 从 rc.d 链接经 init.d 入口到脚本实体. 最多允许这两次跳转,
// 缺少中间入口, 链接成环或归档缺失最终内容时停止升级.
func completeAsset(entries map[string]string, name string) bool {
	for range 3 {
		target, ok := entries[name]
		if !ok || target == "" {
			return ok
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(name), target)
		}
		if expected := layout.AssetTarget(name); expected != name && target != expected {
			return false
		}
		name = target
	}
	return false
}
