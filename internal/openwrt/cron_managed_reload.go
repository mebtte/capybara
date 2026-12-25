package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

type cronChange struct {
	file, next cronFile
	state      cronState
	pending    bool
}

func managedCronPending(path, record string) (bool, error) {
	_, err := readManagedFile(path, inspectPrivateRecord, int64(len(record)), func(data []byte) bool {
		return string(data) == record
	})
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	case errors.Is(err, syscall.ELOOP), errors.Is(err, os.ErrPermission), errors.Is(err, os.ErrInvalid):
		return false, ErrCronConflict
	}
	return err == nil, err
}

// 先登记待重载, 中断后重新核对当前任务表, 保留这期间新增的其它任务.
func (m cronManager) commitManagedCron(ctx context.Context, job cronChange, marker, record string) error {
	if job.file == job.next && !job.pending {
		return m.commit(ctx, job.file, job.next, job.state, true)
	}
	if !job.pending {
		if err := installManagedFile(marker, record); err != nil {
			return err
		}
	}
	err := m.commitReload(ctx, job.file, job.next, job.state, true, job.pending)
	// 本次新增的标记在成功回滚后可清理. 恢复前的旧标记保留到重载完成.
	if errors.Is(err, ErrCronRollback) || err != nil && job.pending {
		return err
	}
	dir := filepath.Dir(m.path)
	if syncErr := syncConfigDir(dir); syncErr != nil {
		return syncErr
	}
	pending, readErr := managedCronPending(marker, record)
	if readErr != nil {
		return readErr
	}
	if pending {
		if removeErr := os.Remove(marker); removeErr != nil {
			return removeErr
		}
	}
	if syncErr := syncConfigDir(dir); syncErr != nil {
		return syncErr
	}
	return err
}
