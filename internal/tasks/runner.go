package tasks

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

type outcome struct {
	status   string
	exitCode *int
	output   string
}

const maxOutput = 32 << 10

type scriptOutput []byte

// 合并输出至同一管道. 缓冲区满后持续排空, 让大量输出的脚本正常退出.
func (o *scriptOutput) Write(p []byte) (int, error) {
	*o = append(*o, p[:min(len(p), maxOutput+1-len(*o))]...)
	return len(p), nil
}

func (o scriptOutput) text() string {
	const suffix = "\n[输出已截断]"
	output := strings.ToValidUTF8(string(o), "\uFFFD")
	if len(o) <= maxOutput && len(output) <= maxOutput {
		return output
	}
	output = output[:min(len(output), maxOutput-len(suffix))]
	for !utf8.ValidString(output) {
		output = output[:len(output)-1]
	}
	return output + suffix
}

func runScript(d Definition, timeout time.Duration) outcome {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	fd := "/proc/self/fd/3"
	if runtime.GOOS == "darwin" {
		fd = "/dev/fd/3"
	}
	// 脚本快照通过匿名管道交给解释器, 进程参数只含固定入口. 脚本自己的
	// 标准输入读 /dev/null, 避免 read 等命令吞掉后续脚本内容.
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `umask 077; exec "$1" "$2" 3<&0 </dev/null`,
		"capybara-task", InterpreterPath(d.Interpreter), fd)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "USER=root", "LOGNAME=root", "SHELL=/bin/sh", "LANG=C.UTF-8"}
	cmd.Stdin = strings.NewReader(strings.ReplaceAll(d.Code, "\r\n", "\n"))
	var output scriptOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	// 单独建立进程组. 超时结束解释器及其派生进程, 并限制后台程序持有管道的等待时间.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	result := outcome{status: "failed", output: output.text()}
	if ctx.Err() != nil {
		result.status = "timeout"
	} else if cmd.ProcessState == nil {
		result.output = "启动脚本失败"
	} else if code := cmd.ProcessState.ExitCode(); code >= 0 {
		result.exitCode = &code
		if err == nil {
			result.status = "success"
		}
	}
	return result
}
