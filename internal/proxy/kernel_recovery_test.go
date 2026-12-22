package proxy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

func TestKernelRecovery(t *testing.T) {
	for _, step := range []string{"downloading", "verified", "published", "linked", "switched", "activated", "committed"} {
		t.Run(step, func(t *testing.T) {
			m := installedKernel(t, firstKernel)
			c, data, err := m.load()
			if err != nil {
				t.Fatal(err)
			}
			before, err := m.snapshot(c, data)
			if err != nil {
				t.Fatal(err)
			}
			pkg, _, binary := testKernelPackage(t)
			c.Previous, c.PreviousKernel = c.Version, c.Kernel
			c.Version, c.Kernel = nextKernel, &pkg
			after, err := render(c)
			if err != nil {
				t.Fatal(err)
			}
			tx := transaction{Before: before, After: after, Link: randomHex(32)}
			target := m.versionPath(nextKernel)
			link := m.path(".link-" + tx.Link)
			tmp := ""
			if step == "downloading" || step == "verified" || step == "published" {
				tx.Preparing = randomHex(32)
				tmp = m.stagingPath(tx)
			}
			if step == "downloading" {
				tx.After = image{}
			}
			if step == "committed" {
				tx.Committed = true
			}
			if err := m.saveTransaction(tx, true); err != nil {
				t.Fatal(err)
			}
			if step == "downloading" || step == "verified" {
				target = tmp
			}
			if err := os.WriteFile(target, binary, 0700); err != nil {
				t.Fatal(err)
			}
			switch step {
			case "linked":
				err = os.Link(target, link)
			case "switched":
				err = m.switchBinary(Config{Version: c.Previous, Kernel: c.PreviousKernel}, c, tx.Link)
			case "activated", "committed":
				err = m.activate(t.Context(), before, after, tx.Link)
			}
			if err != nil {
				t.Fatal(err)
			}
			// 重启后没有检查缓存. 首次恢复在文件已切回, 系统服务尚未就绪时再次失败.
			restarted := isolated(t)
			restarted.root = m.root
			attempts := 0
			restarted.apply = func(context.Context, Config, bool) error {
				attempts++
				if attempts == 1 {
					return context.DeadlineExceeded
				}
				return nil
			}
			if tx.Preparing == "" && !tx.Committed {
				if restarted.Recover(t.Context()) != context.DeadlineExceeded || !restarted.Pending() {
					t.Fatal("恢复中断后应保留日志")
				}
			}
			for range 2 {
				if err := restarted.Recover(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if tx.Committed {
				assertKernel(t, restarted, nextKernel, firstKernel, false)
			} else {
				assertKernel(t, restarted, firstKernel, "", false)
				if exists(m.versionPath(nextKernel)) {
					t.Fatal("残留新版本")
				}
			}
			if exists(link) || tmp != "" && exists(tmp) {
				t.Fatal("残留临时文件")
			}
		})
	}
}

func TestKernelUpdateConflicts(t *testing.T) {
	for _, name := range []string{"same-file-content", "removed-backup", "modified-backup"} {
		t.Run(name, func(t *testing.T) {
			m := installedKernel(t, firstKernel)
			pkg, data, binary := testKernelPackage(t)
			m.latest.Store(&kernelRelease{nextKernel, pkg.Archive})
			q := Command{Action: "upload", Revision: snapshotState(t, m).Service.PackageRevision}
			dst := m.versionPath(nextKernel)
			old := m.versionPath(firstKernel)
			err := m.Execute(t.Context(), q, bytes.NewReader(data), func(p Progress) {
				if p.Message != "正在校验上传的内核" {
					return
				}
				if name == "same-file-content" {
					// 同一份官方文件由管理员写入, 独占改名失败后仍应保留.
					if err := os.WriteFile(dst, binary, 0700); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.Rename(old, m.path("moved")); err != nil {
						t.Fatal(err)
					}
					if name == "modified-backup" {
						if err := os.WriteFile(old, []byte("admin"), 0700); err != nil {
							t.Fatal(err)
						}
					}
				}
			})
			if err == nil || m.Pending() {
				t.Fatal(name, err)
			}
			if name == "same-file-content" {
				if !errors.Is(err, ErrConflict) || verifyBinary(dst, pkg.Binary) != nil {
					t.Fatal(err)
				}
			} else if exists(dst) {
				t.Fatal("旧内核已移动, 应停止切换")
			}
			if data, err := os.ReadFile(m.path("mihomo")); err != nil || string(data) != "old kernel" {
				t.Fatal("活动入口发生变化")
			}
		})
	}
}
