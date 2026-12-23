package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

const trafficReload = "capybara-traffic-reload-v1\n"

func (m cronManager) trafficMarker() string {
	return filepath.Join(filepath.Dir(m.path), ".capybara-traffic.pending")
}

func (m cronManager) trafficPending() (bool, error) {
	_, err := readManagedFile(m.trafficMarker(), inspectPrivateRecord, int64(len(trafficReload)), func(data []byte) bool {
		return string(data) == trafficReload
	})
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	case errors.Is(err, syscall.ELOOP), errors.Is(err, os.ErrPermission), errors.Is(err, os.ErrInvalid):
		return false, ErrCronConflict
	}
	return err == nil, err
}

// 采样和归档计划在同一份任务表中原子替换. 先登记待重载, 若进程在替换后退出,
// 下次启动核对现有计划再重载 crond, 保留这期间新增的其它任务.
func (m cronManager) commitTraffic(ctx context.Context, job archiveCron) error {
	if job.file == job.next && !job.pending {
		return m.commit(ctx, job.file, job.next, job.state, true)
	}
	if !job.pending {
		if err := installManagedFile(m.trafficMarker(), trafficReload); err != nil {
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
	pending, readErr := m.trafficPending()
	if readErr != nil {
		return readErr
	}
	if pending {
		if removeErr := os.Remove(m.trafficMarker()); removeErr != nil {
			return removeErr
		}
	}
	if syncErr := syncConfigDir(dir); syncErr != nil {
		return syncErr
	}
	return err
}
