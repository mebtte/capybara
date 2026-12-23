package openwrt

import (
	"os"
	"path/filepath"
	"strings"

	"capybara/internal/layout"
)

const hookDir = layout.Dir + "/hooks"

type serviceHook struct {
	name, entry, target string
}

// 安装完成后由固定的程序链接标识新布局. 旧程序仍按原位置管理普通文件.
func hookFor(root, name string) (serviceHook, error) {
	if root == "" {
		root = "/"
	}
	entry := filepath.Join(root, name)
	h := serviceHook{name: name, entry: entry, target: entry}
	bin := filepath.Join(root, layout.Bin)
	info, err := os.Lstat(bin)
	if os.IsNotExist(err) || err == nil && info.Mode().IsRegular() {
		return h, nil
	}
	if err != nil || !layout.TrustedLink(bin, filepath.Join(root, layout.Program)) ||
		!layout.TrustedDir(filepath.Join(root, "/opt")) || !layout.TrustedDir(filepath.Join(root, layout.Dir)) {
		return h, os.ErrPermission
	}
	return installedHook(root, name)
}

// 安装前先核对现有父目录. 尚未发布程序链接时也能用同一规则预检目标.
func installedHook(root, name string) (serviceHook, error) {
	if root == "" {
		root = "/"
	}
	root = filepath.Clean(root)
	h := serviceHook{name: name, entry: filepath.Join(root, name), target: filepath.Join(root, hookDir, filepath.Base(name))}
	for _, path := range []string{h.entry, h.target} {
		for dir := filepath.Dir(path); dir != root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if _, err := os.Lstat(dir); !os.IsNotExist(err) && !layout.TrustedDir(dir) {
				return h, os.ErrPermission
			}
		}
	}
	return h, nil
}

// sysupgrade 既要保留原有系统入口, 也要保存每份实际内容. 清单中的路径始终以路由器根目录为准.
func hookKeep(original string) string {
	var out strings.Builder
	out.WriteString(original)
	for path := range strings.Lines(original) {
		out.WriteString(filepath.Join(hookDir, filepath.Base(strings.TrimSpace(path))) + "\n")
	}
	return out.String()
}

func (h serviceHook) content(data string) string {
	if h.target != h.entry && (h.name == AccessKeepPath && data == accessKeep || h.name == LimitKeepPath && data == limitKeep ||
		h.name == wifiMeterKeepPath && data == wifiMeterKeep) {
		return hookKeep(data)
	}
	return data
}

func (h serviceHook) readFrom(path string, mode managedRead) (string, error) {
	buf, err := readManagedFile(path, mode, 128<<10, func(data []byte) bool {
		switch h.name {
		case wifiMeterNetPath, wifiMeterKeepPath:
			return validWiFiMeterAsset(h.name, string(data))
		case LimitHookPath, LimitKeepPath:
			return ValidLimitAsset(h.name, data)
		default:
			return ValidAccessAsset(h.name, data) || h.name == accessHookPath && legacyAccessDeny(data) != ""
		}
	})
	return string(buf), err
}

func (h serviceHook) read(mode managedRead) (string, error) {
	if h.entry != h.target && !layout.TrustedLink(h.entry, h.target) {
		if _, err := os.Lstat(h.entry); os.IsNotExist(err) {
			return "", os.ErrNotExist
		}
		return "", os.ErrPermission
	}
	return h.readFrom(h.target, mode)
}
