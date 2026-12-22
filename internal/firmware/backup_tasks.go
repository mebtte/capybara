package firmware

import (
	"archive/tar"
	"context"
	"os"
	"path/filepath"
	"regexp"

	"capybara/internal/openwrt"
	"capybara/internal/tasks"
)

// 原生备份可能覆盖整个数据目录. 脚本只恢复生效版本, 历史库只恢复一致快照.
// 过滤同一目录内受管文件的临时副本和本次开机的执行锁.
var (
	taskData = regexp.MustCompile(`^(task-[0-9a-f]{32}(\.lock|-[0-9a-f]{64}\.script)|` +
		`task-(pending|cleanup)\.json|task-runs\.db(-journal|-wal|-shm)?|\.capybara-[0-9]+)$`)
	cronTemp = regexp.MustCompile(`^/etc/crontabs/\.capybara-(cron-)?[0-9]+$`)
)

func (files historyFiles) includeTasks(root, base string) error {
	scripts, err := openwrt.TaskBackupFiles(root)
	if err != nil || (len(scripts) == 0 && files[filepath.Join(base, "webdav.json")] == nil) {
		return err
	}
	// 同步开关和手动任务版本均以 root 任务表为准. 一并打包原表, 保留管理员的其它任务.
	cron, err := os.Lstat(filepath.Join(root, openwrt.RootCrontabPath))
	if len(scripts) == 0 && (os.IsNotExist(err) || (err == nil && cron.Mode().IsRegular() && cron.Size() == 0)) {
		return nil
	}
	if err != nil {
		return err
	}
	if !cron.Mode().IsRegular() || cron.Mode()&0022 != 0 {
		return os.ErrPermission
	}
	files[openwrt.RootCrontabPath] = cron
	for _, script := range scripts {
		name := filepath.Join(base, script)
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil {
			return err
		}
		if info.Mode() != 0600 {
			return os.ErrPermission
		}
		files[name] = info
	}
	return nil
}

// 即使有脚本正在运行, SQLite 快照也只包含已提交的记录. 还原后按实际执行锁核对中断.
func backupTaskRuns(ctx context.Context, dst *tar.Writer, data, base, dir string) error {
	history := tasks.History{Dir: data}
	if info, err := os.Lstat(history.Path()); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	} else if info.Mode() != 0600 {
		return os.ErrPermission
	}
	f, err := os.CreateTemp(dir, "runs-snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := history.Snapshot(ctx, f); err != nil {
		return err
	}
	return backupFile(dst, f, filepath.Join(base, filepath.Base(history.Path())), 0600)
}
