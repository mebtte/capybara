package proxy

import (
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"capybara/internal/layout"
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
	keepFile      = "/lib/upgrade/keep.d/" + platformName
	networkScript = Root + "/network.uc"
	monitorScript = Root + "/monitor"
	runDir        = "/var/run/" + platformName
)

type platformFile struct {
	root, path string
	mode       fs.FileMode
	content    []byte
}

func script(name string) string {
	data, err := platformFiles.ReadFile("assets/" + name)
	if err != nil {
		panic(err)
	}
	return strings.ReplaceAll(string(data), "@root@", Root)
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

// 固件备份同时保存服务入口和实际脚本. 两个热插拔入口名称相同, 目标按事件目录区分.
var AssetPaths = func() []string {
	paths := []string{initScript, ifaceHook, dhcpHook, bootLink, stopLink, keepFile, networkScript, monitorScript}
	for _, name := range paths {
		if target := layout.AssetTarget(name); target != name {
			paths = append(paths, target)
		}
	}
	return paths
}()

// 相关脚本独立于卡皮巴拉. 引用关系按启动顺序部署, 卸载逆序清理.
func platformAssets() []platformFile { return platformAssetsAt("/") }

func platformAssetsAt(root string) []platformFile {
	// 旧转发器在独立进程内仍按旧目录读取文件. 清单额外保留已迁移设备的兼容链接.
	keep := Root + "/\n" + layout.LegacyProxy + "\n" + strings.Join(AssetPaths, "\n") + "\n"
	return []platformFile{
		{root, networkScript, 0600, []byte(networkProgram() + "syncNetwork(ARGV[0]);\n")},
		{root, monitorScript, 0700, []byte(script("monitor"))},
		{root, keepFile, 0644, []byte(keep)},
		{root, ifaceHook, 0755, []byte(script("hotplug"))},
		{root, dhcpHook, 0755, []byte(script("hotplug"))},
		{root, initScript, 0755, []byte(script("service"))},
	}
}

// 只迁移已发布的受管脚本. 新脚本也能读取旧模板, 事务回滚时恢复原 DNS 路径.
func (a platformFile) legacy(data []byte) bool {
	switch a.path {
	case keepFile:
		return digestOf(data) == "cfda1c489a75aae0bdae97b0395c185e6a2798b89f4e4b8b04ba395d36ce978c"
	case ifaceHook, dhcpHook:
		return digestOf(data) == "572f5f1691ef7d4ae8a06cc0f2d49a0363cec7e2db391c992728c05d94cbe3ce"
	case monitorScript:
		return digestOf(data) == "ccf1e475182a3d41e442b9386228c8d6a8e97cc4b1f4cd3668bf9f2c97136dad"
	case networkScript:
		return slices.Contains([]string{
			"bb848e962c748d458d8056d56cdad88ac9c4c6a3837209e2e7482c86889249fd",
			"ec17bf1bbed039016438266b150ecff431fdbffae597ca70b562bbe209613a54",
			"8ae1b1b24e5f001ff00f6f82f5ee5cd4bc9099c6c7b88a773ea943145a62ad94",
			"7d7341647bc48b348412b70d6207b07327b3d64f073a514dae4729bf6046f888",
			"661ffdd3b2460c018ef0bee42d08afefef7f19377e2fcc35656bd3f4bbfa15e1",
		}, digestOf(data))
	case initScript:
		return slices.Contains([]string{
			"b386523fe9b0ea807929148b5a441a43e2b5fae6f2d266541ff30bf8e749f543",
			"e6f6b8800d09acc62523f85c7c2e7d1bfebd8e146c7327d866c509ff8f631a4d",
			"22b2001054d94dfa32c10688da4b00aff6545741113ca71f0951539eb0e417a2",
			"16cf9d5ed23919232588e9d0cf61b4319ea70dd4f9d96e2125298a176f24a189",
			"b2db8830ecb77a1cf79c27f9716c6fad6172471aadba70e04c67cf224b19e6b6",
		}, digestOf(data))
	}
	return false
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
