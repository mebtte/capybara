package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"capybara/internal/atomicfile"
	"capybara/internal/diagnostics"
)

// /var/run 记录同一次开机内的 UCI 提交和重载. 路由器重启后 dnsmasq 直接读取正式配置.
func (f deviceField[R]) begin(change deviceChange[R]) error {
	raw, err := json.Marshal(change)
	if err != nil {
		return err
	}
	err = installManagedFile(f.path, string(raw))
	if errors.Is(err, errManagedSync) || errors.Is(err, os.ErrExist) {
		return f.pending
	}
	return err
}

func (f deviceField[R]) readChange(path string) (*deviceChange[R], error) {
	var change deviceChange[R]
	_, err := readManagedFile(path, recoverPrivateRecord, 4096, func(raw []byte) bool {
		if json.Unmarshal(raw, &change) != nil || change.MAC == "" || DeviceMAC(change.MAC) != change.MAC ||
			!change.Before.valid() || change.Before == change.After || !change.Before.canSet(change.After) {
			return false
		}
		want, err := json.Marshal(change)
		return err == nil && bytes.Equal(raw, want)
	})
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case errors.Is(err, os.ErrInvalid), errors.Is(err, os.ErrPermission):
		return nil, f.blocked
	case err != nil:
		return nil, f.pending
	}
	return &change, nil
}

// 已核对的记录先改名. 清理中断时只补做删除, 避免再次重载服务.
func (f deviceField[R]) finish(change deviceChange[R]) error {
	current, err := f.readChange(f.path)
	if err != nil {
		return err
	}
	if current == nil || *current != change {
		return f.blocked
	}
	done := f.path + ".done"
	if atomicfile.RenameNew(f.path, done) != nil || os.Remove(done) != nil {
		return f.pending
	}
	return nil
}

func (f deviceField[R]) recover(ctx context.Context) error {
	unlock, err := f.client.lockDeviceDHCP(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return f.resume(ctx)
}

// 重试只让 dnsmasq 接续加载已提交的配置. 保存和回滚都可能在提交前后中断.
func (f deviceField[R]) resume(ctx context.Context) error {
	done := f.path + ".done"
	if old, err := f.readChange(done); err != nil {
		return err
	} else if old != nil && os.Remove(done) != nil {
		return f.pending
	}
	change, err := f.readChange(f.path)
	if err != nil || change == nil {
		return err
	}
	current, err := f.read(ctx, change.MAC)
	if err == nil && (current == change.Before || current == change.After) {
		if !f.client.dnsmasqRunning(ctx) {
			return f.pending
		}
		current, err = f.reload(ctx, change.MAC, current)
	}
	switch {
	case errors.Is(err, ErrHostsPending):
		return f.blocked
	case errors.Is(err, f.unsupported), errors.Is(err, f.changed),
		err == nil && current != change.Before && current != change.After:
		// 管理员已经接管该租约, 保留其配置并结束本次操作.
		diagnostics.Warn(ctx, f.action, "skipped", diagnostics.Reason("conflict"))
	case err != nil:
		return f.pending
	default:
		diagnostics.Info(ctx, f.action, "recovered")
	}
	return f.finish(*change)
}
