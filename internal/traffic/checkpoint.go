package traffic

import (
	"context"
	"errors"
	"time"

	"capybara/internal/openwrt"
)

var errCycleChanged = errors.New("traffic: accounting cycle changed during sampling")

// UTC 起点标识统计周期, 本地日期标识对应的 nlbwmon 归档文件.
func sameCycle(before, after time.Time) bool {
	a, b := cycleStart(before), cycleStart(after)
	return before.Format(time.DateOnly) == after.Format(time.DateOnly) && a.Equal(b) && a.Format(time.DateOnly) == b.Format(time.DateOnly)
}

// 损坏的读数也可能被用于登记待重置请求, 同样需要确认所属周期.
func (s sample) verifyCycle(ctx context.Context, src Source, readErr error) error {
	if readErr != nil && !errors.Is(readErr, openwrt.ErrInvalidTrafficSample) {
		return readErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now, err := src.LocalTime(ctx)
	if err != nil {
		return err
	}
	if !sameCycle(s.at, now) {
		return errCycleChanged
	}
	return readErr
}

// 普通查询只采样. 主动重置和恢复已受理的重置共用同一套落盘与配置校验.
func (h *History) sample(ctx context.Context, src Source, mac string, checkpoint bool, resetAt int64) (sample, error) {
	s, err := h.live(ctx, src, mac, checkpoint)
	// 只重采一次. 时钟持续跳变时保留原基准, 由下次查询重试.
	if errors.Is(err, errCycleChanged) {
		s, err = h.live(ctx, src, mac, checkpoint)
	}
	// 开机校时可能回到重置之前. 在写入 nlbwmon 或修正 SQLite 基准前核对时间顺序.
	if err == nil && s.at.Unix() < resetAt {
		err = errors.New("traffic: sample predates the device reset")
	}
	if checkpoint {
		if err == nil {
			err = s.checkpoint(ctx, src, mac)
		}
		// 在 SQLite 发布新基准前淘汰旧样本, 避免并发查询把较小的旧值误判为计数回退.
		h.forgetSample(mac)
	}
	h.discardMismatchedCache(err)
	return s, err
}

// 先确认 nlbwmon 已保存本次采样, 再允许 SQLite 保存基准. 期间继续产生的流量仍计入重置后的增量.
func (s sample) checkpoint(ctx context.Context, src Source, mac string) error {
	day := cycleStart(s.at).Format(time.DateOnly)
	if ctx.Err() != nil {
		return ErrResetCheckpoint
	}
	if err := src.CommitTraffic(ctx, day, mac, s.row); err != nil {
		// 采样后服务发生切换时, 先修复运行配置再重新确认重置.
		if errors.Is(err, openwrt.ErrNLBWMismatch) {
			return err
		}
		return ErrResetCheckpoint
	}
	// 跨周期或更改时区可能导致同一份计数落到其它日期的文件.
	now, err := src.LocalTime(ctx)
	if err != nil || ctx.Err() != nil || !sameCycle(s.at, now) {
		return ErrResetCheckpoint
	}
	return nil
}
