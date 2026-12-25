package openwrt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"capybara/internal/layout"
	"capybara/internal/rebootlock"
	"capybara/internal/update"
)

type serviceInstaller struct {
	root   string
	run    func(*exec.Cmd) error
	settle time.Duration
}

func systemInstaller() (serviceInstaller, error) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return serviceInstaller{}, errors.New("请以 root 身份在 OpenWrt 上管理卡皮巴拉服务")
	}
	for _, name := range []string{"/etc/rc.common", "/lib/functions/procd.sh", "/sbin/procd", "/bin/ubus"} {
		if info, err := os.Stat(name); err != nil || !info.Mode().IsRegular() {
			return serviceInstaller{}, fmt.Errorf("请检查 OpenWrt 的 procd 服务环境: %s", name)
		}
	}
	return serviceInstaller{root: "/", run: (*exec.Cmd).Run, settle: 2 * time.Second}, nil
}

func InstallService(ctx context.Context, script string) (cleanupErr, err error) {
	i, err := systemInstaller()
	if err != nil {
		return nil, err
	}
	// 从内核运行的映像复制, 即使解压目录中的同名文件被替换也能安装当前版本.
	source, err := os.Open("/proc/self/exe")
	if err != nil {
		return nil, err
	}
	defer source.Close()
	path, pathErr := os.Readlink(source.Name())
	cleanupErr, err = i.install(ctx, source, path, script)
	if err == nil && pathErr != nil {
		cleanupErr = fmt.Errorf("无法读取安装源路径: %w", pathErr)
	}
	return cleanupErr, err
}

// 安装和卸载共用互斥锁, 同时持有系统重启保护.
func (i serviceInstaller) lock() (func(), error) {
	guard, err := rebootlock.Activity(filepath.Join(i.root, rebootlock.Path))
	if err != nil {
		return nil, err
	}
	lock, err := rebootlock.Exclusive(filepath.Join(i.root, "/var/run/capybara-install.lock"))
	if err != nil {
		guard.Close()
		return nil, fmt.Errorf("请检查是否已有安装或卸载任务: %w", err)
	}
	return func() {
		lock.Close()
		guard.Close()
	}, nil
}

func (i serviceInstaller) script(body string) serviceFile {
	f := i.file(layout.Init, layout.Script, strings.NewReader(body), int64(len(body)))
	f.isScript = true
	return f
}

func (i serviceInstaller) install(ctx context.Context, source *os.File, sourcePath, script string) (cleanupErr, err error) {
	unlock, err := i.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	program := i.file(layout.Bin, layout.Program, source, info.Size())
	init := i.script(script)
	if err := i.inspectFiles(&program, &init, true); err != nil {
		return nil, err
	}
	if _, _, err := i.registration(ctx); err != nil {
		return nil, err
	}
	if err := i.installFiles(ctx, &program, &init); err != nil {
		return nil, err
	}
	if err := i.activate(ctx, program, init); err != nil {
		return nil, fmt.Errorf("%w. 请用 logread -e capybara 查看日志, 处理后重新运行 capybara install", err)
	}
	if err := program.removeSource(sourcePath, info); err != nil {
		return fmt.Errorf("清理安装源 %s 失败: %w", sourcePath, err), nil
	}
	return nil, nil
}

func (i serviceInstaller) inspectFiles(program, init *serviceFile, restore bool) error {
	if err := i.directories(false); err != nil {
		return err
	}
	if _, err := i.bootLinks(); err != nil {
		return err
	}
	if err := program.inspect(); err != nil {
		return err
	}
	if err := checkServiceHooks(i.root); err != nil {
		return err
	}
	if err := layout.PrepareData(i.root, false); err != nil {
		return installCheck("migration_data", layout.DataLink, err)
	}
	if restore {
		if err := init.restoreEntry(); err != nil {
			return err
		}
	}
	if err := init.inspect(); err != nil {
		return err
	}
	for _, f := range []*serviceFile{program, init} {
		if f.legacy != nil {
			if err := layout.CheckMigration(f.entry, f.path); err != nil {
				return f.entryError(err)
			}
		}
	}
	return nil
}

func (i serviceInstaller) installFiles(ctx context.Context, program, init *serviceFile) error {
	if err := i.directories(true); err != nil {
		return err
	}
	// 旧版更新记录中的候选程序仍在 /usr/bin. 等待旧实例收尾后再切换安装路径.
	if program.legacy != nil {
		if err := i.checkUpdates(); err != nil {
			return err
		}
		if err := i.stop(ctx); err != nil {
			return err
		}
		lock, err := rebootlock.Exclusive(filepath.Join(i.root, "/var/run/capybara-update.lock"))
		if err != nil {
			return err
		}
		defer lock.Close()
		return i.migrateFiles(program, init)
	}
	return i.placeFiles(program, init)
}

// 手动迁移在旧进程退出后获取更新锁, 在线迁移由持有同一把锁的新进程执行.
func (i serviceInstaller) migrateFiles(program, init *serviceFile) error {
	if err := i.checkUpdates(); err != nil {
		return err
	}
	return i.placeFiles(program, init)
}

func (i serviceInstaller) placeFiles(program, init *serviceFile) error {
	if err := program.place(); err != nil {
		return program.entryError(err)
	}
	if err := layout.PrepareData(i.root, true); err != nil {
		return installCheck("migration_data", layout.DataLink, err)
	}
	if err := migrateServiceHooks(i.root); err != nil {
		return err
	}
	// 服务脚本最后迁移, 中断后启动检查可从仍在原位的入口继续.
	return init.entryError(init.place())
}

func (i serviceInstaller) checkUpdates() error {
	dir, err := layout.DataDir(i.root)
	if err != nil {
		return installCheck("migration_data", layout.DataLink, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return installCheck("migration_data", layout.DataLink, err)
	}
	for _, entry := range entries {
		if update.IsRecoveryRecord(entry.Name()) {
			return installCheck("migration_update", layout.DataLink, errors.New("请先用原服务完成在线更新恢复, 再重新安装"))
		}
	}
	return nil
}
