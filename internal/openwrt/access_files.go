package openwrt

import (
	"errors"
	"os"
)

type accessChanges struct {
	root     string
	files    map[string]string
	added    []string
	previous map[string]string
}

func (a accessChanges) read(name string) (string, error) {
	h, err := hookFor(a.root, name)
	if err != nil {
		return "", ErrManagementAccess
	}
	data, err := h.read()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", ErrManagementAccess
	}
	// 升级预检先校验本机布局对应的备份清单, 再按稳定的系统入口核对版本.
	if err == nil && name == AccessKeepPath {
		if data != h.content(accessKeep) {
			return "", ErrManagementAccess
		}
		return accessKeep, nil
	}
	return data, err
}

func (a *accessChanges) install() error {
	for _, name := range AccessAssetPaths {
		data := a.files[name]
		if !ValidAccessAsset(name, []byte(data)) {
			return ErrManagementAccess
		}
		// 先读, 让重复启动保持原文件和闪存写入次数.
		h, err := hookFor(a.root, name)
		if err != nil {
			return err
		}
		old, err := h.ensure(data)
		if err != nil {
			return err
		}
		if old == "" {
			a.added = append(a.added, name)
		} else if old != h.content(data) {
			if name != accessInputPath && name != accessHookPath {
				return ErrManagementAccess
			}
			// 已完成替换但目录同步失败时, 仍可用原文回滚.
			err := h.replace(old, data)
			if err != nil && !errors.Is(err, errManagedSync) {
				return err
			}
			if a.previous == nil {
				a.previous = make(map[string]string)
			}
			a.previous[name] = old
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (a accessChanges) undo() {
	for name, old := range a.previous {
		if h, err := hookFor(a.root, name); err == nil {
			_ = h.replace(a.files[name], old)
		}
	}
	for _, name := range a.added {
		if h, err := hookFor(a.root, name); err == nil {
			_ = h.remove(a.files[name])
		}
	}
}
