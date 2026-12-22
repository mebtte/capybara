package proxy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

// 使用隔离目录和小型假内核, 模拟先更新模板, 尚未写入设备配置时断电.
func interruptedEdit(t *testing.T) (*Manager, transaction) {
	t.Helper()
	m := isolated(t)
	if err := directory(m.root); err != nil {
		t.Fatal(err)
	}
	const version = "v1.20.1"
	pkg, _, code := testKernelPackage(t)
	if err := os.WriteFile(m.versionPath(version), code, 0700); err != nil {
		t.Fatal(err)
	}
	c := Config{Version: version, Kernel: &pkg, Secret: randomHex(32)}
	before, err := render(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.activate(t.Context(), image{}, before, randomHex(32)); err != nil {
		t.Fatal(err)
	}
	c.Groups = []Group{{ID: "g0123456789abcdef", Name: "group", Strategy: "fallback", Members: []Member{}}}
	after, err := render(c)
	if err != nil {
		t.Fatal(err)
	}
	tx := transaction{Before: before, After: after}
	if err := m.saveTransaction(tx, true); err != nil {
		t.Fatal(err)
	}
	if err := replace(m.path(templateFile), after.Template); err != nil {
		t.Fatal(err)
	}
	return m, tx
}

func TestProxyInterruptedRecovery(t *testing.T) {
	m, tx := interruptedEdit(t)
	attempts := 0
	m.apply = func(ctx context.Context, c Config, installed bool) error {
		attempts++
		if !installed || len(c.Groups) != 0 {
			t.Fatal("恢复目标发生变化")
		}
		if attempts == 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	if err := m.Recover(t.Context()); !errors.Is(err, context.DeadlineExceeded) || !m.Pending() {
		t.Fatal(err)
	}
	if err := m.verifyFiles(tx.Before, tx.Before); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := m.Recover(t.Context()); err != nil || m.Pending() {
			t.Fatal(err)
		}
	}
	if attempts != 2 {
		t.Fatal(attempts)
	}
}

func TestProxyRecoveryExternalConflict(t *testing.T) {
	m, tx := interruptedEdit(t)
	external := []byte("administrator")
	if err := replace(m.path(configFile), external); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); !errors.Is(err, ErrConflict) || !m.Pending() {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{configFile: external, templateFile: tx.After.Template} {
		if got, err := readFile(m.path(name)); err != nil || !bytes.Equal(got, want) {
			t.Fatal(name, err)
		}
	}
	if err := replace(m.path(configFile), tx.After.Settings); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); err != nil || m.Pending() {
		t.Fatal(err)
	}
	if err := m.verifyFiles(tx.Before, tx.Before); err != nil {
		t.Fatal(err)
	}
}

func TestProxyRecoveryCleanupOnly(t *testing.T) {
	m, tx := interruptedEdit(t)
	if err := replace(m.path(configFile), tx.After.Settings); err != nil {
		t.Fatal(err)
	}
	tx.Committed = true
	if err := m.saveTransaction(tx, false); err != nil {
		t.Fatal(err)
	}
	m.apply = func(context.Context, Config, bool) error { t.Fatal("清理时重启了服务"); return nil }
	if err := m.Recover(t.Context()); err != nil || m.Pending() {
		t.Fatal(err)
	}
	if err := m.verifyFiles(tx.After, tx.After); err != nil {
		t.Fatal(err)
	}
}

func TestProxyRecoveryPreparation(t *testing.T) {
	m := isolated(t)
	if err := directory(m.root); err != nil {
		t.Fatal(err)
	}
	after, err := render(Config{Secret: randomHex(32), Version: recommended, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	tx := transaction{After: after, Preparing: randomHex(32)}
	if err := m.saveTransaction(tx, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.stagingPath(tx), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Recover(t.Context()); err != nil || m.Pending() {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.stagingPath(tx)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := m.verifyFiles(image{}, image{}); err != nil {
		t.Fatal(err)
	}
}

func TestProxyRollbackAndLock(t *testing.T) {
	m, tx := interruptedEdit(t)
	if err := m.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	m.apply = func(ctx context.Context, c Config, installed bool) error {
		attempts++
		if m.Recover(ctx) != ErrBusy || m.Execute(ctx, Command{}, nil, nil) != ErrBusy {
			t.Fatal("重复操作进入写锁")
		}
		if attempts == 1 {
			return errStartup
		}
		return nil
	}
	q := Command{Action: "subscription", Name: "test", URL: "https://example.org"}
	if err := m.Execute(t.Context(), q, nil, nil); !errors.Is(err, errStartup) || m.Pending() || attempts != 2 {
		t.Fatal(err, attempts)
	}
	if err := m.verifyFiles(tx.Before, tx.Before); err != nil {
		t.Fatal(err)
	}
	m.preflight = func(context.Context, Config) error { return ErrConflict }
	if err := m.Execute(t.Context(), q, nil, nil); !errors.Is(err, ErrConflict) || m.Pending() || attempts != 2 {
		t.Fatal(err)
	}
}

func TestProxyVerifyActiveChange(t *testing.T) {
	m, tx := interruptedEdit(t)
	if err := m.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	config, err := loadConfig(tx.Before.Settings)
	if err != nil {
		t.Fatal(err)
	}
	active := m.path("mihomo")
	if err := m.verifyActive(active, config.Kernel.Binary); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(active, bytes.Repeat([]byte("x"), int(config.Kernel.Binary.Size)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.verifyActive(active, config.Kernel.Binary); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestProxyPreparingState(t *testing.T) {
	m, _ := interruptedEdit(t)
	if snapshotState(t, m).Service.Reason == "" {
		t.Fatal("缺少待恢复提示")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if snapshotState(t, m).Service.Reason != "" {
		t.Fatal("正在写入时显示了恢复告警")
	}
	if _, err := m.Devices(); !errors.Is(err, ErrBusy) {
		t.Fatal("在写入期间确认清理", err)
	}
}
