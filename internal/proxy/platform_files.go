package proxy

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"capybara/internal/layout"
)

type assetState struct {
	path string
	data []byte
}

// 只对入口对应的受管实体进行读写. 旧版普通文件和迁移中的入口也须核对完整内容.
func (a platformFile) inspect() (assetState, error) {
	path, err := layout.AssetPath(a.root, a.path)
	if err != nil {
		return assetState{}, layoutFailure(err)
	}
	data, err := readFile(path)
	if err != nil {
		return assetState{}, err
	}
	if data != nil && !bytes.Equal(a.content, data) && !a.legacy(data) {
		return assetState{}, ErrConflict
	}
	return assetState{path: path, data: data}, nil
}

func (a platformFile) ensure(install bool) error {
	state, err := a.inspect()
	if err != nil {
		return err
	}
	if !install {
		if err := layout.UnlinkAsset(a.root, a.path); err != nil {
			return layoutFailure(err)
		}
		return discard(state.path)
	}
	dir := filepath.Dir(state.path)
	if state.data == nil {
		if os.MkdirAll(dir, 0755) != nil {
			return ErrStorage
		}
	}
	if !bytes.Equal(state.data, a.content) {
		if err := writeMode(state.path, a.content, state.data == nil, a.mode); err != nil {
			return err
		}
	}
	st, err := os.Lstat(state.path)
	if err != nil || !st.Mode().IsRegular() {
		return ErrConflict
	}
	if st.Mode().Perm() != a.mode {
		if os.Chmod(state.path, a.mode) != nil || syncDir(dir) != nil {
			return ErrStorage
		}
	}
	// 原入口在交换前后始终可用. 新装时先持久化脚本, 最后才发布外部入口.
	if err := layout.LinkAsset(a.root, a.path); err != nil {
		return layoutFailure(err)
	}
	return nil
}

func platformAssetState(files []platformFile, installed bool) error {
	for _, a := range files {
		state, err := a.inspect()
		if err != nil {
			return err
		}
		entry := filepath.Join(a.root, a.path)
		if (state.data != nil) != installed || state.path != entry && layout.TrustedLink(entry, state.path) != installed {
			return errors.New("代理脚本缺失或未完成清理, 请修复服务")
		}
		if installed {
			st, err := os.Lstat(state.path)
			if err != nil || st.Mode().Perm() != a.mode {
				return errors.New("代理脚本权限异常, 请修复服务")
			}
		}
	}
	return nil
}

func syncPlatformAssets(files []platformFile, install bool) error {
	if !install {
		files = slices.Clone(files)
		slices.Reverse(files)
	}
	for _, file := range files {
		if err := file.ensure(install); err != nil {
			return err
		}
	}
	return platformAssetState(files, install)
}

// 在目录交换后沿用代理写锁, 先查完所有脚本, 再迁移实际已发布的入口.
// 旧链接可供运行中的进程继续读取. 代理事务自行处理缺失的脚本和撤回中的入口.
func migratePlatformAssets(root string) error {
	var active []platformFile
	for _, file := range platformAssetsAt(root) {
		state, err := file.inspect()
		if err != nil {
			return err
		}
		if state.data == nil {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, file.path)); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		active = append(active, file)
	}
	return syncPlatformAssets(active, true)
}
