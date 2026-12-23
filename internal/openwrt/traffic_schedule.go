package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// 启动时只依赖已经提交的 UCI 配置, 允许 procd 稍后再拉起 nlbwmon.
// 卡皮巴拉从初版开始就在专用目录设置 database_generations=0, 避免提前轮换.
const trafficScheduleCode = nlbwCursor + `
printf("%J", {
	dir: cfg.get("nlbwmon", id, "database_directory"),
	generations: cfg.get("nlbwmon", id, "database_generations"),
	interval
});
`

// ArchiveSchedule 只对外提供故障码和版本. 采样和适用的归档计划均正常时返回零值.
type ArchiveSchedule struct {
	Reason   string `json:"reason"`
	Revision string `json:"revision"`
}

type archiveTarget struct {
	Dir, Generations, Interval, Path string
	PreserveArchive                  bool
}

// TrafficSchedule 与 nlbwmon 配置写入串行. 启动和安装时确认受管计划,
// 页面修复和延迟重试时携带原版本, 只读检查仅返回实际状态.
func (c *Client) TrafficSchedule(ctx context.Context, dbPath string, apply bool, expected string) (ArchiveSchedule, error) {
	select {
	case trafficWrites <- struct{}{}:
		defer func() { <-trafficWrites }()
	case <-ctx.Done():
		return archiveReadFailure(ctx, ctx.Err())
	}
	path, err := filepath.Abs(dbPath)
	if err != nil || dbPath == "" || !persistentTrafficTarget(path) {
		return archiveIssue("config", expected, dbPath)
	}
	return (cronManager{c, RootCrontabPath}).scheduleTraffic(ctx, path, apply, expected)
}

func (m cronManager) scheduleTraffic(ctx context.Context, path string, apply bool, expected string) (ArchiveSchedule, error) {
	target, sourceErr := m.client.trafficSource(ctx)
	if sourceErr != nil && expected != "" {
		// 确认过的修复必须核对原始目标. 暂时读不到配置时沿用上次的版本重试.
		return archiveReadFailure(ctx, sourceErr)
	}
	target.Path = path
	// WAN 独立于 nlbwmon. 配置读取失败时先维护采样任务, 待恢复后再核对归档.
	target.PreserveArchive = sourceErr != nil || target.Dir != "" && target.Generations != "0"
	issue, err := m.ensureTraffic(ctx, target, apply, expected)
	if err != nil || issue.Reason != "" {
		return issue, err
	}
	if sourceErr != nil {
		return archiveReadFailure(ctx, sourceErr)
	}
	if target.PreserveArchive {
		return archiveIssue("config", expected, target)
	}
	return ArchiveSchedule{}, nil
}

func (c *Client) trafficSource(ctx context.Context) (archiveTarget, error) {
	if err := c.nlbwExecutable(nlbwPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return archiveTarget{}, nil
		}
		return archiveTarget{}, err
	}
	var cfg archiveTarget
	if err := c.runUCIScript(ctx, trafficScheduleCode, nil, &cfg); err != nil {
		return archiveTarget{}, err
	}
	if !managedTrafficDir(cfg.Dir) || !dailyInterval(cfg.Interval) {
		return archiveTarget{}, nil
	}
	return cfg, nil
}

func archiveIssue(reason, expected string, fields ...any) (ArchiveSchedule, error) {
	issue := ArchiveSchedule{Reason: reason, Revision: Revision([]any{reason, fields})}
	if expected != "" && expected != issue.Revision {
		return issue, ErrTrafficSetupChanged
	}
	return issue, nil
}

// 读取中断时缺少完整的目标快照. 此版本只允许重新检查, 避免授权未知的配置变更.
func archiveReadFailure(ctx context.Context, err error) (ArchiveSchedule, error) {
	reason := "unavailable"
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		reason = "timeout"
	}
	issue, _ := archiveIssue(reason, "")
	return issue, err
}

// OpenWrt 的 /tmp 和默认 /var 使用 tmpfs. 只有持久化数据库才能接管历史流量.
func persistentTrafficTarget(path string) bool {
	return validTrafficPath(path) && persistentTrafficFS(path)
}

func persistentTrafficFS(path string) bool {
	const tmpfs, ramfs = 0x01021994, 0x858458f6
	var fs syscall.Statfs_t
	return syscall.Statfs(path, &fs) == nil && uint32(fs.Type) != tmpfs && uint32(fs.Type) != ramfs
}

// 手工执行和 cron 使用相同的目标库. 过期命令或临时数据库保留原始文件.
func CheckTrafficTarget(path string) error {
	return archiveCommand.checkTarget(path, RootCrontabPath)
}

func CheckDNSSampleTarget(path string) error {
	return dnsSampleCommand.checkTarget(path, RootCrontabPath)
}

// CheckSampleTarget 仅核对采样任务, 允许在没有 nlbwmon 的路由器上记录 WAN.
func CheckSampleTarget(path string) error {
	return sampleCommand.checkTarget(path, RootCrontabPath)
}

func (cmd trafficCommand) checkTarget(path, cronPath string) error {
	if !persistentTrafficTarget(path) {
		return ErrTrafficConfig
	}
	file, err := readCronFile(cronPath)
	if err != nil {
		return err
	}
	if lines := cmd.lines(file.body); len(lines) != 1 || lines[0] != cmd.line(path) {
		return ErrTrafficConfig
	}
	return nil
}
