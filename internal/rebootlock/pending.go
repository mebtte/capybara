package rebootlock

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// 手动重启和独立运行的 cron 共享同一保护期. /var/run 在下次开机时清空.
const PendingSeconds = 30

var ErrPending = fmt.Errorf("%w: reboot pending", ErrBusy)

// OpenWrt 使用本次开机的运行秒数, 避免校时影响超时. 非 Linux 开发环境使用本地时钟.
func uptime() (int64, error) {
	if runtime.GOOS != "linux" {
		return time.Now().Unix(), nil
	}
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	seconds, _, _ := strings.Cut(string(data), ".")
	return strconv.ParseInt(seconds, 10, 64)
}

func checkPending(f *os.File) error {
	var raw [32]byte
	n, err := f.ReadAt(raw[:], 0)
	if err != nil && err != io.EOF {
		return err
	}
	if n == 0 {
		return nil
	}
	start, err := strconv.ParseInt(string(raw[:n]), 10, 64)
	if err != nil || start < 0 {
		return nil
	}
	now, err := uptime()
	if err != nil {
		return err
	}
	if pendingAt(start, now) {
		return ErrPending
	}
	return nil
}

func pendingAt(start, now int64) bool {
	return now >= start && now-start < PendingSeconds
}

// Request 在独占锁内先写入标记, 再调用重启命令. 进程提前退出时标记仍有效.
func Request(path string, reboot func() error) error {
	lock, err := Reboot(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	return RequestLocked(lock, reboot)
}

// RequestLocked 用于持有 Reboot 独占锁且已核对任务版本的调用方.
// 保护期从真正提交重启请求时开始计算.
func RequestLocked(lock *os.File, reboot func() error) error {
	now, err := uptime()
	if err != nil {
		return err
	}
	if err := lock.Truncate(0); err != nil {
		return err
	}
	if _, err := lock.WriteString(strconv.FormatInt(now, 10)); err != nil {
		return errors.Join(err, lock.Truncate(0))
	}
	if err := reboot(); err != nil {
		return errors.Join(err, lock.Truncate(0))
	}
	return nil
}
