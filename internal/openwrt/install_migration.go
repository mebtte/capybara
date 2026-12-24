package openwrt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"capybara/internal/layout"
)

var ErrMigrationConflict = errors.New("请核对卡皮巴拉安装文件")

// MigrateInstallation 由完成更新清理的服务调用. 进程一直持有更新锁,
// 使用原位交换保留正在运行的映像, 数据库连接和 procd 的启动状态.
func MigrateInstallation(ctx context.Context, script string) error {
	i, err := systemInstaller()
	if err != nil {
		return err
	}
	source, err := os.Open("/proc/self/exe")
	if err != nil {
		return err
	}
	defer source.Close()
	return i.migrate(ctx, source, script)
}

func (i serviceInstaller) migrate(ctx context.Context, source *os.File, script string) error {
	info, err := source.Stat()
	if err != nil {
		return err
	}
	program := i.file(layout.Bin, layout.Program, source, info.Size())
	init := i.script(script)
	data := filepath.Join(i.root, layout.DataLink)
	if program.linked() && init.linked() && layout.TrustedLink(data, filepath.Join(i.root, layout.Data)) {
		// 最后一次交换可能已生效但目录同步失败, 重试时补齐两侧的持久化.
		return migrationError(errors.Join(
			installCheck("migration_directory", filepath.Dir(layout.Init), syncConfigDir(filepath.Dir(init.entry))),
			installCheck("migration_directory", filepath.Dir(layout.Script), syncConfigDir(filepath.Dir(init.path))),
			i.migrateServiceDirs(),
		))
	}
	unlock, err := i.lock()
	if err != nil {
		return err
	}
	defer unlock()
	// 只接管由标准 procd 脚本启动的当前进程. 单独运行和已撤回的服务保留原状.
	if _, err := os.Lstat(init.entry); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, pid, err := i.registration(probe)
	if errors.Is(err, errRegistrationConflict) {
		return errors.Join(ErrMigrationConflict, err)
	}
	if err != nil || pid != os.Getpid() {
		return err
	}
	if err := i.inspectFiles(&program, &init, false); err != nil {
		return migrationError(err)
	}
	// 重试时文件可能已被另一个版本替换. 只移动仍指向本进程映像的既有入口.
	current, err := os.Stat(program.entry)
	if err != nil {
		return migrationError(program.entryError(err))
	}
	if !os.SameFile(current, info) {
		return program.entryError(fmt.Errorf("%w: %s", ErrMigrationConflict, program.entry))
	}
	if init.legacy == nil && (init.installed == nil || !init.linked()) {
		return init.entryError(fmt.Errorf("%w: %s", ErrMigrationConflict, init.entry))
	}
	if _, err := os.Stat(data); err != nil {
		return migrationError(installCheck("migration_data", layout.DataLink, err))
	}
	if _, err := os.Lstat(init.pendingEntry()); !os.IsNotExist(err) {
		if err == nil {
			err = fmt.Errorf("请核对卸载记录 %s", init.pendingEntry())
		}
		return migrationError(installCheck("migration_uninstall", "/etc/init.d/.capybara-uninstall.pending", err))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := i.directories(true); err != nil {
		return migrationError(err)
	}
	if err := i.migrateFiles(&program, &init); err != nil {
		return migrationError(err)
	}
	return migrationError(i.migrateServiceDirs())
}

// 持有更新锁的服务按目录原子切换. 先完成各个可迁移的目录, 再由各服务在
// 自己的配置锁内恢复事务和更新脚本. 单个目录冲突时其余服务仍可独立恢复.
func (i serviceInstaller) migrateServiceDirs() error {
	var result error
	for _, name := range []string{layout.DoH, layout.Proxy, layout.DNS} {
		if err := layout.PrepareService(i.root, name); err != nil {
			reason := "migration_hooks"
			if errors.Is(err, os.ErrExist) {
				reason = "migration_occupied"
			}
			result = errors.Join(result, installCheck(reason, name, err))
		}
	}
	return result
}

// 短暂的设备和存储故障交给调度器. 目录冲突或管理员改动等待核对后重试.
func migrationError(err error) error {
	if err == nil {
		return nil
	}
	for _, retry := range []error{syscall.EIO, syscall.ENOSPC, syscall.EROFS, syscall.EBUSY, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM, syscall.ETIMEDOUT, syscall.EAGAIN} {
		if errors.Is(err, retry) {
			return err
		}
	}
	return errors.Join(ErrMigrationConflict, err)
}
