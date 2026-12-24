package proxy

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"capybara/internal/layout"
)

// 旧版程序在单独目录运行. 新旧代理共享目录 inode 和写锁, 面板可在任一步中断后重试.
func legacyPlatform(t *testing.T) (string, *Manager) {
	t.Helper()
	root := t.TempDir()
	old := filepath.Join(root, layout.LegacyProxy)
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	before, err := render(Config{Secret: randomHex(32), Version: recommended, Rules: Rules{Direct: []string{"router.example"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(filepath.Join(old, configFile), before.Settings, true); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(filepath.Join(old, templateFile), before.Template, true); err != nil {
		t.Fatal(err)
	}
	for _, file := range platformAssetsAt(root) {
		path := filepath.Join(root, strings.Replace(file.path, Root, layout.LegacyProxy, 1))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		body := bytes.ReplaceAll(file.content, []byte(Root), []byte(layout.LegacyProxy))
		if file.path == keepFile {
			body, err = os.ReadFile("testdata/keep")
			if err != nil {
				t.Fatal(err)
			}
		}
		if !file.legacy(body) {
			t.Fatalf("旧版脚本摘要不匹配: %s", file.path)
		}
		if err := os.WriteFile(path, body, file.mode); err != nil {
			t.Fatal(err)
		}
	}
	return root, &Manager{root: filepath.Join(root, Root)}
}

func TestProxyLayoutMigration(t *testing.T) {
	root, m := legacyPlatform(t)
	if _, err := m.ReadRules(); !errors.Is(err, ErrConflict) {
		t.Fatal("旧目录被误判为空配置", err)
	}
	if release, err := m.lock(); !errors.Is(err, ErrConflict) {
		if release != nil {
			release()
		}
		t.Fatal("迁移前创建了新目录", err)
	}
	old := &Manager{root: filepath.Join(root, layout.LegacyProxy)}
	// 迁移前有一次未完成的内核下载, 恢复时按保存的 ID 定位新目录下的暂存文件.
	c, settings, err := old.load()
	if err != nil {
		t.Fatal(err)
	}
	before, err := old.snapshot(c, settings)
	if err != nil {
		t.Fatal(err)
	}
	tx := transaction{Before: before, Preparing: randomHex(32)}
	if err := old.saveTransaction(tx, true); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(old.stagingPath(tx), []byte("partial"), true); err != nil {
		t.Fatal(err)
	}
	unlock, err := old.lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := layout.PrepareService(root, Root); err != nil {
		unlock()
		t.Fatal(err)
	}
	err = m.Recover(t.Context())
	unlock()
	if !errors.Is(err, ErrBusy) {
		t.Fatal("迁移后与旧进程的写锁失效", err)
	}
	files := platformAssetsAt(root)
	// 模拟部分脚本已发布, 且另一个入口刚交换就停电.
	if err := syncPlatformAssets(files[:3], true); err != nil {
		t.Fatal(err)
	}
	if err := layout.LinkAsset(root, ifaceHook); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if m.Pending() || exists(m.stagingPath(tx)) || m.verifyFiles(before, before) != nil {
		t.Fatal("原代理事务恢复失败")
	}
	if rules, err := m.ReadRules(); err != nil || len(rules) != 1 || rules[0].Value != "router.example" {
		t.Fatal(rules, err)
	}
	for _, file := range files {
		entry := filepath.Join(root, file.path)
		target := filepath.Join(root, layout.AssetTarget(file.path))
		if target != entry && !layout.TrustedLink(entry, target) {
			t.Fatal(entry, target)
		}
		got, err := os.ReadFile(entry)
		if err != nil || !bytes.Equal(got, file.content) {
			t.Fatal(file.path, err)
		}
		if file.path == keepFile {
			paths := strings.Fields(string(got))
			for _, name := range append(slices.Clone(AssetPaths), Root+"/", layout.LegacyProxy) {
				if !slices.Contains(paths, name) {
					t.Fatal("缺少备份项", name)
				}
			}
		} else if bytes.Contains(got, []byte(layout.LegacyProxy)) || !bytes.Contains(got, []byte(Root)) {
			t.Fatal("代理脚本路径错误", file.path)
		}
	}
	if err := syncPlatformAssets(files, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range AssetPaths {
		if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatal("脚本清理后仍有入口或实体", name)
		}
	}
}

func TestProxyLayoutPreservesEdits(t *testing.T) {
	root, m := legacyPlatform(t)
	if err := layout.PrepareService(root, Root); err != nil {
		t.Fatal(err)
	}
	service := filepath.Join(root, initScript)
	source, err := os.ReadFile(service)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(service, []byte("# admin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(service); string(got) != "# admin" {
		t.Fatal("修改了自定义脚本")
	}
	if got, _ := os.ReadFile(filepath.Join(root, ifaceHook)); !bytes.Contains(got, []byte(layout.LegacyProxy)) {
		t.Fatal("预检冲突时其他脚本已被更改")
	}
	if err := os.WriteFile(service, source, 0755); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 同名入口改成指向外部目标时, 保留管理员的链接.
	if err := layout.UnlinkAsset(root, initScript); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ifaceHook), service); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(service); got != filepath.Join(root, ifaceHook) {
		t.Fatal("替换了管理员的链接")
	}
}
