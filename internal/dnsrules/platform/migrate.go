package platform

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/layout"
	"capybara/internal/rebootlock"
)

type deployment struct {
	entry, digest string
	script, keep  []byte
	links         int
}

// 迁移和正常部署共用校验, 先辨认两份文件及开机链接, 再发布任何变更.
func (p platform) inspect() (deployment, error) {
	var d deployment
	if err := layout.CheckService(p.root, layout.DNS); err != nil {
		return d, errors.Join(ErrConflict, err)
	}
	entry, err := layout.AssetPath(p.root, service)
	if err != nil {
		return d, errors.Join(ErrConflict, err)
	}
	d.entry = entry
	if d.script, err = read(entry, 0755); err != nil {
		return d, err
	}
	if d.digest, err = installed(d.script); err != nil {
		return d, err
	}
	if d.links, err = p.links(); err != nil {
		return d, err
	}
	if d.digest != "" {
		existing, err := read(p.path(layout.DNS+"/relay-"+d.digest), 0700)
		if err != nil || existing != nil && digestOf(existing) != d.digest {
			return d, ErrConflict
		}
	}
	if d.keep, err = read(p.path(keep), 0644); err != nil {
		return d, err
	}
	if d.keep != nil && string(d.keep) != legacyBackup && string(d.keep) != backup {
		return d, ErrConflict
	}
	return d, nil
}

// 先让固件备份识别新旧路径, 再原子替换脚本并切换入口. 任一步中断后,
// 通过已发布的清单和脚本模板即可判断下一步, 旧进程仍能读取同一份规则.
func (p platform) deploy(d deployment, digest string) error {
	if err := publish(p.path(keep), 0644, d.keep, []byte(backup)); err != nil || digest == "" {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(d.entry), 0755); err != nil {
		return err
	}
	if err := publish(d.entry, 0755, d.script, script(layout.DNS, digest)); err != nil {
		return err
	}
	err := layout.LinkAsset(p.root, service)
	if errors.Is(err, layout.ErrExchangeUnsupported) || errors.Is(err, syscall.EXDEV) || errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrExist) {
		return errors.Join(ErrConflict, err)
	}
	return err
}

// Migrate 与规则变更共用配置锁. 已停用服务也保留原来的程序摘要和开机状态.
func Migrate(root string) error {
	p := platform{root: root}
	if err := layout.CheckService(root, layout.DNS); err != nil {
		return errors.Join(ErrConflict, err)
	}
	if _, err := os.Lstat(p.path(layout.DNS)); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	lock, err := rebootlock.Exclusive(p.path(layout.DNS + "/config.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	d, err := p.inspect()
	if err != nil || d.script == nil && d.keep == nil {
		return err
	}
	return p.deploy(d, d.digest)
}
