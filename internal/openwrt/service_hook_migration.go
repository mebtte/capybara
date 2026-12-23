package openwrt

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"capybara/internal/layout"
)

func checkServiceHooks(root string) error   { return prepareServiceHooks(root, false) }
func migrateServiceHooks(root string) error { return prepareServiceHooks(root, true) }

// 先在旧服务仍运行时只读预检. 迁移时逐个处理已经部署的入口, 新装由服务按需创建.
func prepareServiceHooks(root string, apply bool) error {
	resolve := installedHook
	if apply {
		resolve = hookFor
	}
	for _, names := range [][]string{AccessAssetPaths, WiFiMeterAssetPaths, {LimitKeepPath, LimitHookPath}} {
		for _, name := range names {
			h, err := resolve(root, name)
			if err == nil {
				err = h.migrate(apply)
			}
			if err != nil {
				return installCheck("migration_hooks", name, fmt.Errorf("请核对系统文件 %s 及其安装目标 %s: %w", h.entry, h.target, err))
			}
		}
	}
	return nil
}

func (h serviceHook) prepareDir() error {
	dir := filepath.Dir(h.target)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if !layout.TrustedDir(dir) {
		return os.ErrPermission
	}
	return syncConfigDir(filepath.Dir(dir))
}

func (h serviceHook) migrate(apply bool) error {
	if h.entry == h.target {
		return nil
	}
	mode := inspectAsset
	if apply {
		mode = recoverAsset
	}
	info, err := os.Lstat(h.entry)
	if os.IsNotExist(err) {
		// 入口尚未发布或已撤回时, 仅接受完整且可识别的目标文件.
		_, err = h.readFrom(h.target, mode)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		if _, err := h.readFrom(h.entry, mode); err != nil {
			return err
		}
		if _, err := os.Lstat(h.target); !os.IsNotExist(err) && !layout.TrustedLink(h.target, h.target) {
			return os.ErrPermission
		}
		if !apply {
			return layout.CheckMigration(h.entry, h.target)
		}
		if err := h.prepareDir(); err != nil {
			return err
		}
		if err := layout.Migrate(h.entry, h.target, info); err != nil {
			return err
		}
	}
	current, err := h.read(mode)
	if errors.Is(err, os.ErrNotExist) && layout.TrustedLink(h.entry, h.target) {
		return nil
	}
	if err != nil {
		return err
	}
	// 交换后中断时, 下次只需补齐备份清单.
	if next := h.content(current); apply && next != current {
		return h.replace(current, next)
	}
	return nil
}
