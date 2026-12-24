package update

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// 交接双方都从登记过的程序读取构建标签. 在 OpenWrt 上直接执行已验证的文件描述符.
func (file cleanupFile) version(ctx context.Context) (string, error) {
	f, err := file.verified()
	if err != nil {
		return "", ErrVerification
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, file.path, "version")
	if runtime.GOOS == "linux" {
		cmd.Path = "/proc/self/fd/3"
		cmd.ExtraFiles = []*os.File{f}
	}
	out, err := cmd.Output()
	tag, ok := strings.CutSuffix(string(out), "\n")
	if err != nil || !ok || !IsRelease(tag) || file.check() != nil {
		return "", ErrVerification
	}
	return tag, nil
}

// CheckUpgrade 在仍可回退到原程序的试运行阶段复核实际来源.
func (t *Trial) CheckUpgrade(ctx context.Context, target, sources string) error {
	// 原程序按交接时的完整文件属性和入口链接识别. 探测版本前后都要确认安装未变化.
	if !t.originalInstalled() {
		return ErrVerification
	}
	current, err := t.original.version(ctx)
	if err != nil || !t.originalInstalled() {
		return ErrVerification
	}
	return (Release{Version: target, UpgradeFrom: sources}).CheckUpgrade(current)
}
