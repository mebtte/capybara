package proxy

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed assets/*
var platformFiles embed.FS

const (
	platformName  = "capybara-proxy"
	initScript    = "/etc/init.d/" + platformName
	ifaceHook     = "/etc/hotplug.d/iface/96-" + platformName
	dhcpHook      = "/etc/hotplug.d/dhcp/96-" + platformName
	bootLink      = "/etc/rc.d/S98" + platformName
	stopLink      = "/etc/rc.d/K10" + platformName
	networkScript = Root + "/network.uc"
	runDir        = "/var/run/" + platformName
)

type platformFile struct {
	path    string
	mode    fs.FileMode
	content []byte
}

func script(name string) string {
	data, err := platformFiles.ReadFile("assets/" + name)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// 初次安装预检和安装后的原生入口复用同一套规则.
func networkProgram() string {
	var program strings.Builder
	program.WriteString(`let fs = require("fs"), root = "` + Root + `", runDir = "` + runDir + `";
`)
	for _, name := range []string{"helpers", "devices", "localdns", "rules", "routing", "controller", "meter", "runtime"} {
		program.WriteString(script(name + ".uc"))
	}
	return program.String()
}

// 相关脚本独立于卡皮巴拉. 引用关系按启动顺序部署, 卸载逆序清理.
func platformAssets() []platformFile {
	return []platformFile{
		{networkScript, 0600, []byte(networkProgram() + "syncNetwork(ARGV[0]);\n")},
		{Root + "/monitor", 0700, []byte(script("monitor"))},
		{ifaceHook, 0755, []byte(script("hotplug"))},
		{dhcpHook, 0755, []byte(script("hotplug"))},
		{"/lib/upgrade/keep.d/" + platformName, 0644, []byte(script("keep"))},
		{initScript, 0755, []byte(script("service"))},
	}
}

// 只迁移已发布的受管脚本. 新脚本也能读取旧模板, 事务回滚时恢复原 DNS 路径.
func (a platformFile) legacy(data []byte) bool {
	switch {
	case strings.HasSuffix(a.path, networkScript):
		return slices.Contains([]string{
			"ec17bf1bbed039016438266b150ecff431fdbffae597ca70b562bbe209613a54",
			"8ae1b1b24e5f001ff00f6f82f5ee5cd4bc9099c6c7b88a773ea943145a62ad94",
			"7d7341647bc48b348412b70d6207b07327b3d64f073a514dae4729bf6046f888",
			"661ffdd3b2460c018ef0bee42d08afefef7f19377e2fcc35656bd3f4bbfa15e1",
		}, digestOf(data))
	case strings.HasSuffix(a.path, initScript):
		return slices.Contains([]string{
			"e6f6b8800d09acc62523f85c7c2e7d1bfebd8e146c7327d866c509ff8f631a4d",
			"22b2001054d94dfa32c10688da4b00aff6545741113ca71f0951539eb0e417a2",
			"16cf9d5ed23919232588e9d0cf61b4319ea70dd4f9d96e2125298a176f24a189",
			"b2db8830ecb77a1cf79c27f9716c6fad6172471aadba70e04c67cf224b19e6b6",
		}, digestOf(data))
	}
	return false
}

func (a platformFile) inspect() (bool, error) {
	data, err := readFile(a.path)
	if err != nil || data == nil {
		return false, err
	}
	if !bytes.Equal(a.content, data) && !a.legacy(data) {
		return false, ErrConflict
	}
	return true, nil
}
func (a platformFile) ensure(install bool) error {
	found, err := a.inspect()
	if err != nil {
		return err
	}
	dir := filepath.Dir(a.path)
	if !install {
		if !found {
			return nil
		}
		return discard(a.path)
	}
	if found {
		data, err := readFile(a.path)
		if err != nil {
			return err
		}
		if !bytes.Equal(a.content, data) {
			if !a.legacy(data) {
				return ErrConflict
			}
			if err := writeMode(a.path, a.content, false, a.mode); err != nil {
				return err
			}
		}
	} else {
		if os.MkdirAll(dir, 0755) != nil {
			return ErrStorage
		}
		if err := writeMode(a.path, a.content, true, a.mode); err != nil {
			return err
		}
	}
	st, err := os.Lstat(a.path)
	if err != nil || !st.Mode().IsRegular() {
		return ErrConflict
	}
	if st.Mode().Perm() != a.mode {
		if os.Chmod(a.path, a.mode) != nil || syncDir(dir) != nil {
			return ErrStorage
		}
	}
	return nil
}
func platformAssetState(files []platformFile, installed bool) error {
	for _, a := range files {
		exists, err := a.inspect()
		if err != nil {
			return err
		}
		if exists != installed {
			return errors.New("代理脚本缺失或未完成清理, 请修复服务")
		}
		if installed {
			st, err := os.Lstat(a.path)
			if err != nil || st.Mode().Perm() != a.mode {
				return errors.New("代理脚本权限异常, 请修复服务")
			}
		}
	}
	return nil
}
func syncPlatformAssets(files []platformFile, install bool) error {
	if !install {
		files = slices.Clone(files)
		slices.Reverse(files)
	}
	for _, file := range files {
		if err := file.ensure(install); err != nil {
			return err
		}
	}
	return platformAssetState(files, install)
}

// 开机链接同名时检查目标, 防止 rc.common 覆盖管理员入口.
func platformLinks(enabled bool) (bool, error) {
	matches := true
	links, err := filepath.Glob("/etc/rc.d/[SK]??" + platformName)
	if err != nil {
		return false, ErrStorage
	}
	for _, link := range links {
		if link != bootLink && link != stopLink {
			return false, ErrConflict
		}
	}
	for _, path := range []string{bootLink, stopLink} {
		dest, err := os.Readlink(path)
		if errors.Is(err, fs.ErrNotExist) {
			matches = matches && !enabled
			continue
		}
		if err != nil || dest != "../init.d/"+platformName {
			return false, ErrConflict
		}
		matches = matches && enabled
	}
	return matches, nil
}
