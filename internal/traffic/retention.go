package traffic

import (
	"context"
	"errors"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// nlbwmon 保留当前和前一周期, 为换日与时区切换留出缓冲.
const retainedDays = 2

var (
	ErrArchiveRead    = errors.New("traffic: archive unavailable or changed")
	ErrArchiveWrite   = errors.New("traffic: could not commit archive")
	ErrArchiveCleanup = errors.New("traffic: could not remove archived file")
)

type archiveSource interface {
	Source
	TrafficFingerprint(context.Context, string) (string, error)
	VerifyTrafficDay(context.Context, string, string, map[string]openwrt.Traffic) error
	RemoveTrafficDay(context.Context, string, string) error
}

type archiveStore interface {
	TrafficArchiveFingerprint(context.Context, string) (string, bool, error)
	ArchiveTrafficDay(context.Context, string, string, map[string]store.TrafficCounts) error
	PruneTraffic(context.Context, string, []string) error
}

// Compact 每天由独立进程执行. 受管目录的旧明细按日汇总后存入 SQLite.
// 先处理最旧文件. 单日损坏时继续处理其他日期, 数据库故障则保留剩余原件.
func Compact(ctx context.Context, src archiveSource, db archiveStore, syncDB func() error) (int, error) {
	now, err := src.LocalTime(ctx)
	if err != nil {
		return 0, err
	}
	start := cycleStart(now)
	oldest := start.AddDate(0, 0, 1-historyDays).Format(time.DateOnly)
	files, err := archiveFiles(ctx, src)
	var queue []archiveDay
	var keep []string
	if err == nil && files.Managed && !files.Missing {
		queue = orderedDays(start, files.Days)
		keep = []string{}
		for _, day := range queue {
			if day.age >= historyDays {
				keep = append(keep, day.name)
			}
		}
	}
	// 首先回收过期空间. nlbwmon 停运或目录缺失时, 仍可安全清理本机的日统计.
	if pruneErr := db.PruneTraffic(ctx, oldest, keep); pruneErr != nil {
		return 0, ErrArchiveWrite
	}
	if err != nil {
		return 0, err
	}
	var first error
	var count int
	expired := len(keep)
	keep = keep[:0]
	for _, day := range slices.Backward(queue) {
		if day.age < retainedDays {
			break
		}
		if err := ctx.Err(); err != nil {
			return count, err
		}
		err := compactDay(ctx, src, db, syncDB, day)
		if err == nil {
			count++
			continue
		}
		if errors.Is(err, ErrArchiveWrite) {
			return count, err
		}
		// 清理失败的旧文件仍需保留原指纹, 下次执行时继续核对管理员的修改.
		if day.age >= historyDays {
			keep = append(keep, day.name)
		}
		if first == nil {
			first = err
		}
	}
	// 只有清理了窗口外的原件才需再次释放对应指纹. 中断后下次扫描可补做.
	if len(keep) < expired {
		if err := db.PruneTraffic(ctx, oldest, keep); err != nil {
			return count, ErrArchiveWrite
		}
	}
	return count, first
}

func archiveFiles(ctx context.Context, src Source) (openwrt.TrafficFiles, error) {
	daily, err := src.TrafficDaily(ctx)
	if err != nil {
		return openwrt.TrafficFiles{}, err
	}
	if !daily {
		return openwrt.TrafficFiles{}, ErrNotDaily
	}
	files, err := src.TrafficFiles(ctx)
	if files.Available != nil && *files.Available < storageReserve {
		warnLowSpace(ctx, *files.Available)
	}
	if err != nil {
		return files, ErrArchiveRead
	}
	return files, nil
}

func compactDay(ctx context.Context, src archiveSource, db archiveStore, syncDB func() error, day archiveDay) error {
	saved, daily, err := db.TrafficArchiveFingerprint(ctx, day.name)
	if err != nil {
		return ErrArchiveWrite
	}
	fingerprint, err := src.TrafficFingerprint(ctx, day.name)
	if err != nil || fingerprint == "" || (saved != "" && fingerprint != saved) {
		return ErrArchiveRead
	}
	// 仅有旧版指纹时, 从保留期内的原件补齐每日统计. 新文件在 nlbw 解析前后必须完全一致.
	shouldArchive := !daily && day.age < historyDays
	if saved == "" || shouldArchive {
		rows, err := src.TrafficDay(ctx, day.name)
		if err != nil || rows == nil {
			return ErrArchiveRead
		}
		if err := src.VerifyTrafficDay(ctx, day.name, fingerprint, rows); err != nil {
			return ErrArchiveRead
		}
		if shouldArchive {
			counts := make(map[string]store.TrafficCounts, len(rows))
			for mac, row := range rows {
				counts[mac] = store.TrafficCounts(row)
			}
			if err := db.ArchiveTrafficDay(ctx, day.name, fingerprint, counts); err != nil {
				return ErrArchiveWrite
			}
		}
	}
	// 先完成 SQLite 提交以及日志所在目录的同步, 再由文件层核验同一个指纹并清理.
	if err := syncDB(); err != nil {
		return ErrArchiveWrite
	}
	if ctx.Err() != nil || src.RemoveTrafficDay(ctx, day.name, fingerprint) != nil {
		return ErrArchiveCleanup
	}
	return nil
}
