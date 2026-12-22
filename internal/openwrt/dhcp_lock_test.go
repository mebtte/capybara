package openwrt

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"capybara/internal/rebootlock"
)

func TestDHCPLockAcrossProcesses(t *testing.T) {
	const key = "CAPYBARA_TEST_DHCP_LOCK"
	c := testClient(t)
	if path := os.Getenv(key); path != "" {
		// 子进程有独立的 dhcpWrites. 配置检查和写入均需等父进程完成重载.
		c.dhcpLockPath = path
		for _, read := range []bool{true, false} {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			var err error
			if read {
				_, err = c.Hosts(ctx)
			} else {
				err = c.SetHosts(ctx, HostsRevision(nil), []Host{})
			}
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) || len(dhcpWrites) != 0 {
				t.Fatal(read, err)
			}
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := c.lockDeviceDHCP(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestDHCPLockAcrossProcesses$")
	cmd.Env = append(os.Environ(), key+"="+c.dhcpLockPath)
	output, err := cmd.CombinedOutput()
	unlock()
	if err != nil {
		t.Fatal(err, string(output))
	}
	// 释放后重试成功, UCI 读取、提交、重载和回读期间文件锁均存在.
	var saved bool
	c.run = func(cmd *exec.Cmd) error {
		if file, err := rebootlock.Exclusive(c.dhcpLockPath); !errors.Is(err, rebootlock.ErrBusy) {
			if file != nil {
				file.Close()
			}
			t.Fatal("DHCP operation outside file lock", cmd.Path, err)
		}
		if cmd.Path == dnsmasqService {
			return nil
		}
		answer := "[]"
		if cmd.Args[2] == hostsWriteCode {
			answer, saved = "ok", true
		} else if saved {
			answer = `[{"name":"nas.lan","ip":"192.0.2.1"}]`
		}
		_, err := io.WriteString(cmd.Stdout, answer)
		return err
	}
	if err := c.SetHosts(t.Context(), HostsRevision(nil), []Host{{"nas.lan", "192.0.2.1"}}); err != nil || !saved {
		t.Fatal(err)
	}
}

func TestDHCPRejectsForeignLock(t *testing.T) {
	c := testClient(t)
	if err := os.Symlink(c.shadowPath, c.dhcpLockPath); err != nil {
		t.Fatal(err)
	}
	if err := c.SetHosts(t.Context(), HostsRevision(nil), []Host{}); !errors.Is(err, errUnavailable) || len(dhcpWrites) != 0 {
		t.Fatal(err)
	}
}
