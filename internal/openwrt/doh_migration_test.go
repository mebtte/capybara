package openwrt

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"capybara/internal/doh"
	"capybara/internal/layout"
)

// 用旧版本的路径, 原始脚本和权限构造已在运行的 S18 服务.
func legacyDoHFixture(t *testing.T) (*dohFixture, dohImage) {
	t.Helper()
	f := newDoHFixture(t, false)
	initial, err := f.readDoH(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before, _ := initial.Image.settings()
	cfg := before.Config
	cfg.Enabled = true
	image := newDoHTransaction(initial, before, cfg, false).After
	settings, _ := image.settings()
	settings.Assets = map[string]string{}
	files := map[string]string{}
	var keep []string
	for _, path := range DoHAssetPaths {
		if path != layout.AssetTarget(dohService) {
			keep = append(keep, strings.ReplaceAll(path, dohDir+"/", layout.LegacyDoH+"/"))
		}
	}
	slices.Sort(keep)
	for name, body := range dohAssets() {
		path := strings.ReplaceAll(name, dohDir+"/", layout.LegacyDoH+"/")
		body = strings.ReplaceAll(body, dohDir+"/", layout.LegacyDoH+"/")
		if name == dohKeep {
			body = strings.Join(keep, "\n") + "\n"
		}
		settings.Assets[path] = Revision(body)
		files[path] = body
	}
	config, _ := json.Marshal(settings)
	files[legacyDoHFile] = string(config)
	for path, body := range files {
		f.write(path, body)
		mode := dohMode(path)
		if path == legacyDoHFile {
			mode = 0600
		}
		if err := os.Chmod(f.dohPath(path), mode); err != nil {
			t.Fatal(err)
		}
	}
	image.Files = files
	f.dns = image.DNS
	f.running = true
	if err := f.reloadDNSMasq(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.dohRun(t.Context(), dohService, "enable"); err != nil {
		t.Fatal(err)
	}
	health, _ := json.Marshal(doh.Health{Generation: settings.Generation, CheckedAt: time.Now().Unix(), State: "running", Results: make([]doh.Result, len(settings.Providers))})
	f.write(dohHealth, string(health))
	return f, image
}

const legacyDoHFile = layout.LegacyDoH + "/config.json"

func TestDoHDirectoryMigration(t *testing.T) {
	f, old := legacyDoHFixture(t)
	if err := f.RecoverDoH(t.Context()); !errors.Is(err, doh.ErrConflict) {
		t.Fatal("旧目录迁移前应阻止写入", err)
	}
	if _, err := os.Lstat(f.dohPath(dohDir)); !os.IsNotExist(err) {
		t.Fatal("产生了第二个数据目录", err)
	}
	if err := layout.PrepareService(f.dohRoot, layout.DoH); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.RecoverDoH(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.status("running")
		if !f.boot || !f.running || f.restarts != 0 || !reflect.DeepEqual(f.dns, old.DNS) {
			t.Fatal("迁移改变了服务或上游")
		}
	}
	target := f.dohPath(layout.AssetTarget(dohService))
	if !layout.TrustedLink(f.dohPath(dohService), target) {
		t.Fatal("procd 入口未指向实际脚本")
	}
	if script, err := os.ReadFile(f.dohPath(dohStartLink)); err != nil || string(script) != dohAssets()[dohService] {
		t.Fatal("开机链接无法读取新脚本", err)
	}
	for name, want := range dohAssets() {
		if body, err := f.dohRead(name); err != nil || body != want {
			t.Fatal(name, err)
		}
	}
	// 旧的代理 DNS 转发器和监控进程仍能读到同一份配置.
	if a, err := os.Stat(f.dohPath(legacyDoHFile)); err != nil {
		t.Fatal(err)
	} else if b, err := os.Stat(f.dohPath(dohFile)); err != nil || !os.SameFile(a, b) {
		t.Fatal(err)
	}
}

func TestDoHMigrationRecovery(t *testing.T) {
	f, old := legacyDoHFixture(t)
	if err := layout.PrepareService(f.dohRoot, layout.DoH); err != nil {
		t.Fatal(err)
	}
	tx := dohTransaction{Relocating: true}
	tx.Before.Files = map[string]string{dohFile: old.Files[legacyDoHFile], dohMonitor: old.Files[legacyDoHMonitor],
		dohService: old.Files[dohService], dohKeep: old.Files[dohKeep]}
	var err error
	tx.After.Files, err = relocatedDoHFiles(tx.Before)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.saveDoHTransaction(&tx, ""); err != nil {
		t.Fatal(err)
	}
	// 每次多完成一步就再次中断, 同时模拟管理员改动.
	for _, name := range []string{dohKeep, dohMonitor, dohService} {
		if err := f.dohPublish(name, tx.Before.Files[name], tx.After.Files[name]); err != nil {
			t.Fatal(err)
		}
		f.write(dohService, "custom service")
		if err := f.RecoverDoH(t.Context()); !errors.Is(err, doh.ErrConflict) {
			t.Fatal(err)
		}
		if body, err := f.dohRead(dohService); err != nil || body != "custom service" {
			t.Fatal("覆盖了管理员脚本", err)
		}
		f.write(dohService, old.Files[dohService])
	}
	if err := f.RecoverDoH(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.status("running")
}

func TestDoHLegacyJournalRecovery(t *testing.T) {
	for _, committed := range []bool{false, true} {
		f, old := legacyDoHFixture(t)
		// 已写入新一份偏好, 在更新事务标记前或清理前断电.
		next, _ := parseDoH(old.Files[legacyDoHFile])
		next.Fallback = !next.Fallback
		next.Generation = Revision(next.Config)
		changed, _ := json.Marshal(next)
		after := old
		after.Files = maps.Clone(old.Files)
		after.Files[legacyDoHFile] = string(changed)
		f.write(legacyDoHFile, string(changed))
		journal, _ := json.Marshal(dohTransaction{Before: old, After: after, Committed: committed})
		path := f.dohPath(filepath.Join(layout.LegacyDoH, "transaction.json"))
		if err := os.WriteFile(path, journal, 0600); err != nil {
			t.Fatal(err)
		}
		if err := layout.PrepareService(f.dohRoot, layout.DoH); err != nil {
			t.Fatal(err)
		}
		f.checkOutlets()
		if err := f.RecoverDoH(t.Context()); err != nil {
			t.Fatal(err)
		}
		raw, _ := f.dohRead(dohFile)
		actual, err := parseDoH(raw)
		if err != nil || actual.Assets[dohMonitor] != dohMonitorRevision || (actual.Fallback == next.Fallback) != committed {
			t.Fatal("恢复后偏好或脚本摘要错误", committed, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}
