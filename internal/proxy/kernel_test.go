package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

const (
	firstKernel = "v1.20.1"
	nextKernel  = "v1.20.2"
)

// 用私有目录中的两个不同文件验证硬链接切换. 隔离 OpenWrt 依赖和控制器.
func installedKernel(t *testing.T, version string) *Manager {
	t.Helper()
	m := isolated(t)
	if err := directory(m.root); err != nil {
		t.Fatal(err)
	}
	old := []byte("old kernel")
	pkg := kernelPackage{Archive: release{10, digestOf([]byte("old gzip"))}, Binary: release{int64(len(old)), digestOf(old)}}
	c := Config{Version: version, Kernel: &pkg, Secret: randomHex(32)}
	if err := os.WriteFile(m.versionPath(c.Version), old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.commit(t.Context(), image{}, c, nil, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
	return m
}

func assertKernel(t *testing.T, m *Manager, version, previous string, enabled bool) Config {
	t.Helper()
	c, _, err := m.load()
	if err != nil || c.Version != version || c.Previous != previous || c.Enabled != enabled || m.Pending() {
		t.Fatal(c.Version, c.Previous, c.Enabled, err)
	}
	if version != "" {
		entry, err := os.Stat(m.path("mihomo"))
		current, statErr := os.Stat(m.versionPath(version))
		if err != nil || statErr != nil || !os.SameFile(entry, current) || verifyBinary(m.path("mihomo"), c.Kernel.Binary) != nil {
			t.Fatal("活动内核校验失败")
		}
	}
	if previous != "" && verifyBinary(m.versionPath(previous), c.PreviousKernel.Binary) != nil {
		t.Fatal("回退内核校验失败")
	}
	return c
}

func TestKernelUpdate(t *testing.T) {
	m := installedKernel(t, firstKernel)
	pkg, data, _ := testKernelPackage(t)
	version := nextKernel
	checks, downloads := 0, 0
	client := *downloadClient
	client.Transport = coreRoundTrip(func(req *http.Request) *http.Response {
		switch req.URL.String() {
		case kernelLatestURL:
			checks++
			info := fmt.Sprintf(`{"tag_name":%q,"draft":false,"prerelease":false,"assets":[{"name":%q,"state":"uploaded","size":%d,"digest":"sha256:%s"}]}`,
				version, kernelAsset(version), len(data), pkg.Archive.Digest)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(info))}
		case kernelURL(version):
			downloads++
			return &http.Response{StatusCode: 200, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
		default:
			t.Fatal(req.URL)
			return nil
		}
	})
	m.client = &client
	service := func() Service { return snapshotState(t, m).Service }
	start := service()
	if start.Latest != "" || start.Recommended != firstKernel || checks != 0 || downloads != 0 {
		t.Fatal(start)
	}
	check := Command{Action: "check-update", Revision: start.Revision}
	submit(t, m, check)
	fresh := service()
	if fresh.Version != firstKernel || fresh.Latest != version || fresh.Recommended != version || fresh.Size != int64(len(data)) ||
		fresh.DownloadURL != kernelURL(version) || fresh.Revision != start.Revision || downloads != 0 || checks != 1 {
		t.Fatal(fresh)
	}
	if _, err := m.UploadSize(start.PackageRevision); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if size, err := m.UploadSize(fresh.PackageRevision); err != nil || size != fresh.Size {
		t.Fatal(size, err)
	}
	if err := m.Check(Command{Action: "install", Revision: start.Revision}); !errors.Is(err, ErrChanged) {
		t.Fatal("旧的重装请求应重新确认更新", err)
	}
	// 另一端检查到了更新的目标, 旧弹窗的命令在受理和执行时都需拒绝.
	version = "v1.21.0"
	submit(t, m, check)
	q := Command{Action: "update", Revision: fresh.PackageRevision}
	if m.Check(q) != ErrChanged || m.Execute(t.Context(), q, nil, nil) != ErrChanged || downloads != 0 {
		t.Fatal("旧的更新请求已执行")
	}
	q.Revision = service().PackageRevision
	submit(t, m, Command{Action: "subscription", Name: "test", URL: "https://example.org"})
	m.deps = func(context.Context) error { t.Fatal("停用时触发了依赖安装"); return nil }
	var progress int64
	err := m.Execute(t.Context(), q, nil, func(p Progress) {
		if p.Downloaded != nil {
			progress = *p.Downloaded
		}
	})
	if err != nil || progress != int64(len(data)) || downloads != 1 || checks != 2 {
		t.Fatal(err, progress, downloads, checks)
	}
	c := assertKernel(t, m, version, firstKernel, false)
	if *c.Kernel != pkg || len(c.Subscriptions) != 1 || service().Recommended != version || !service().Rollback {
		t.Fatal("更新后设置与内核信息异常")
	}
	if m.Check(q) != ErrChanged || m.Check(Command{Action: "update", Revision: service().PackageRevision}) != ErrChanged {
		t.Fatal("同一版本重复更新")
	}
	// 清除进程内的检查记录后仍可离线核对当前版本, 切回上一版本, 再执行清理.
	restarted := isolated(t)
	restarted.root = m.root
	m = restarted
	if s := service(); s.Recommended != version || s.Latest != "" || s.Size != int64(len(data)) {
		t.Fatal(s)
	}
	submit(t, m, Command{Action: "rollback", Revision: service().Revision})
	assertKernel(t, m, firstKernel, version, false)
	submit(t, m, Command{Action: "uninstall", Revision: service().Revision})
	c = assertKernel(t, m, "", "", false)
	if len(c.Subscriptions) != 1 || exists(m.path("mihomo")) || exists(m.versionPath(firstKernel)) || exists(m.versionPath(version)) {
		t.Fatal("卸载后应保留订阅, 清理两个版本")
	}
}

func TestKernelUploadAndRollback(t *testing.T) {
	m := installedKernel(t, firstKernel)
	pkg, data, _ := testKernelPackage(t)
	m.latest.Store(&kernelRelease{nextKernel, pkg.Archive})
	stale := snapshotState(t, m).Service.PackageRevision
	submit(t, m, Command{Action: "start", Revision: snapshotState(t, m).Service.Revision})
	q := Command{Action: "upload", Revision: stale}
	upload := func(data []byte) error { return m.Execute(t.Context(), q, bytes.NewReader(data), nil) }
	if err := upload(data); err != ErrChanged {
		t.Fatal(err)
	}
	q.Revision = snapshotState(t, m).Service.PackageRevision
	corrupt := bytes.Clone(data)
	corrupt[4]++
	if err := upload(corrupt); err != ErrPackage {
		t.Fatal(err)
	}
	assertKernel(t, m, firstKernel, "", true)
	m.ready = func(_ context.Context, c Config) bool { return c.Version == firstKernel }
	if err := upload(data); err == nil || exists(m.versionPath(nextKernel)) {
		t.Fatal("启动核验失败后应撤销新内核", err)
	}
	assertKernel(t, m, firstKernel, "", true)
	m.ready = func(context.Context, Config) bool { return true }
	if err := upload(data); err != nil {
		t.Fatal(err)
	}
	assertKernel(t, m, nextKernel, firstKernel, true)
	submit(t, m, Command{Action: "rollback", Revision: snapshotState(t, m).Service.Revision})
	assertKernel(t, m, firstKernel, nextKernel, true)
	// 复用已核对的版本文件.
	m.client = nil
	submit(t, m, Command{Action: "update", Revision: snapshotState(t, m).Service.PackageRevision})
	assertKernel(t, m, nextKernel, firstKernel, true)
}

func TestKernelConfigMigration(t *testing.T) {
	c := Config{Version: recommended, Secret: randomHex(32)}
	check := func(valid bool) {
		t.Helper()
		data, _ := json.Marshal(c)
		got, err := loadConfig(data)
		if valid && (err != nil || got.Kernel == nil || *got.Kernel != officialPackage) || !valid && !errors.Is(err, ErrConflict) {
			t.Fatal(c.Version, err)
		}
	}
	check(true)
	pkg, _, _ := testKernelPackage(t)
	c.Kernel = &pkg
	check(false)
	c.Version = "../outside"
	check(false)
	c.Version = nextKernel
	c.Previous = c.Version
	check(false)
	c.Previous = ""
	pkg.Binary.Digest = "broken"
	check(false)
	c.Kernel = nil
	check(false)
}

func TestKernelCheckFailure(t *testing.T) {
	m := installedKernel(t, firstKernel)
	m.latest.Store(&kernelRelease{nextKernel, release{123, digestOf([]byte("old"))}})
	old := snapshotState(t, m).Service
	q := Command{Action: "check-update", Revision: old.Revision}
	// 已安装版本的同名产物摘要发生变化, 检查失败后清除上次候选, 允许重新检查.
	client := *downloadClient
	body := strings.ReplaceAll(kernelReleaseJSON, "v1.20.0", firstKernel)
	client.Transport = coreRoundTrip(func(*http.Request) *http.Response {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
	})
	m.client = &client
	if m.Execute(t.Context(), q, nil, nil) == nil || m.Check(Command{Action: "update", Revision: old.PackageRevision}) != ErrChanged {
		t.Fatal("检查失败后仍可更新至旧目标")
	}
	assertKernel(t, m, firstKernel, "", false)
	body = kernelReleaseJSON
	submit(t, m, q)
	if s := snapshotState(t, m).Service; s.Latest != "v1.20.0" || s.Recommended != firstKernel {
		t.Fatal(s)
	}
}

func TestKernelInspectFailure(t *testing.T) {
	m := installedKernel(t, firstKernel)
	pkg, data, _ := testKernelPackage(t)
	m.latest.Store(&kernelRelease{nextKernel, pkg.Archive})
	m.inspect = func(ctx context.Context, path, version string) error {
		if version != nextKernel || verifyBinary(path, pkg.Binary) != nil {
			t.Fatal("版本检查前应校验暂存文件")
		}
		return errStartup
	}
	q := Command{Action: "upload", Revision: snapshotState(t, m).Service.PackageRevision}
	if err := m.Execute(t.Context(), q, bytes.NewReader(data), nil); err != errStartup || exists(m.versionPath(nextKernel)) {
		t.Fatal(err)
	}
	assertKernel(t, m, firstKernel, "", false)
}
