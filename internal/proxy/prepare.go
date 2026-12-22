package proxy

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"capybara/internal/atomicfile"
)

// 返回 true 表示需要把已校验的临时文件发布到版本路径.
type preparation func(tmp string, next *Config) (bool, error)

func (m *Manager) prepareImage(ctx context.Context, before image, next Config) (image, error) {
	if next.Previous != "" {
		// 下载期间管理员可能已移动旧版文件. 确认回退所需的独立版本文件仍可用.
		old, err := loadConfig(before.Settings)
		if err != nil {
			return image{}, err
		}
		if old.Version == next.Previous {
			if err := m.verifyActive(m.versionPath(next.Previous), next.PreviousKernel.Binary); err != nil {
				return image{}, err
			}
		}
	}
	// 停用时保留已安装的程序版本. 旧版在下次启用并补齐依赖后再迁移.
	if next.Version == "" {
		next.Relay = ""
	} else if next.Enabled {
		next.Relay = relayDigest()
	}
	if err := m.checkRelayChange(ctx, before, next); err != nil {
		return image{}, err
	}
	return render(next)
}

func (m *Manager) begin(ctx context.Context, before image, c Config, prepare preparation) (transaction, error) {
	tx := transaction{Before: before, Link: randomHex(32)}
	staged := false
	var err error
	if prepare != nil {
		// 下载前先登记唯一的暂存路径. 此时只知道官方压缩包摘要.
		tx.Preparing = randomHex(32)
		if err = m.saveTransaction(tx, true); err != nil {
			return tx, err
		}
		staged, err = prepare(m.stagingPath(tx), &c)
		if err == nil {
			err = ctx.Err()
		}
	}
	if err == nil {
		tx.After, err = m.prepareImage(ctx, before, c)
	}
	if err != nil {
		if prepare != nil {
			if cleanupErr := m.cancelPrepare(tx); cleanupErr != nil {
				return tx, cleanupErr
			}
		}
		return tx, err
	}
	if staged {
		// 发布前持久化解压后的摘要, 保证改名后立刻断电也能安全识别新文件.
		if err := m.saveTransaction(tx, false); err != nil {
			return tx, err
		}
		if err := atomicfile.RenameNew(m.stagingPath(tx), m.versionPath(c.Version)); err != nil {
			if cleanupErr := m.cancelPrepare(tx); cleanupErr != nil {
				return tx, cleanupErr
			}
			if errors.Is(err, fs.ErrExist) {
				return tx, ErrConflict
			}
			return tx, ErrStorage
		}
		if syncDir(m.root) != nil {
			return tx, ErrStorage
		}
	}
	tx.Preparing = ""
	return tx, m.saveTransaction(tx, prepare == nil)
}

func (m *Manager) stagingPath(tx transaction) string {
	return m.path(".kernel-" + tx.Preparing)
}

func (m *Manager) cancelPrepare(tx transaction) error {
	if !keyPattern.MatchString(tx.Preparing) {
		return ErrConflict
	}
	tmp := m.stagingPath(tx)
	if _, err := os.Lstat(tmp); err == nil {
		// 暂存文件仍在表示独占改名尚未完成. 先撤销目标登记, 再清理暂存文件,
		// 即使恢复再次中断, 也保留管理员在下载期间放入的同名文件.
		if tx.After.Settings != nil {
			tx.After = image{}
			if err := m.saveTransaction(tx, false); err != nil {
				return err
			}
		}
		if err := discard(tmp); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return ErrStorage
	}
	return m.cleanup(tx.After, tx.Before)
}
