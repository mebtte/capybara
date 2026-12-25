package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 正式安装和本机开发部署共用同一份 procd 脚本.
//
//go:embed deploy/capybara.init
var initScript string

const (
	installUsage   = "用法: capybara install\n以 root 身份在 OpenWrt 安装并启动卡皮巴拉, 设置开机自启. 成功后自动清理安装源文件."
	uninstallUsage = "用法: capybara uninstall\n以 root 身份在 OpenWrt 停止并卸载卡皮巴拉系统服务, 保留程序和数据."
)

func serviceCommand(addr, path string, args []string, out io.Writer) error {
	help := installUsage
	failure, success := "安装失败", "卡皮巴拉已启动, 已设置开机自启."
	uninstall := args[0] == "uninstall"
	if uninstall {
		help = uninstallUsage
		failure, success = "卸载失败", "卡皮巴拉系统服务已卸载, 已保留程序和数据."
	}
	if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
		_, err := fmt.Fprintln(out, help)
		return err
	}
	if len(args) != 1 || addr != "" || path != store.DefaultPath {
		return errors.New(help)
	}
	ctx := context.Background()
	var cleanupErr, err error
	if uninstall {
		err = openwrt.UninstallService(ctx, initScript)
	} else {
		cleanupErr, err = openwrt.InstallService(ctx, initScript)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", failure, err)
	}
	if cleanupErr != nil {
		success += "\n" + cleanupErr.Error()
	}
	_, err = fmt.Fprintln(out, success)
	return err
}
