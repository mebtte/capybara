package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestDeviceProxyRunning(t *testing.T) {
	m := isolated(t)
	calls := 0
	m.ready = func(ctx context.Context, c Config) bool {
		calls++
		return c.Version == recommended && ctx.Err() == nil
	}
	if running, err := m.DeviceProxyRunning(t.Context()); running || err != nil || calls != 0 {
		t.Fatal("disabled", running, err, calls)
	}
	if err := directory(m.root); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(Config{Version: recommended, Enabled: true, Secret: randomHex(32)})
	if err != nil || replace(m.path(configFile), data) != nil {
		t.Fatal("config", err)
	}
	if running, err := m.DeviceProxyRunning(t.Context()); !running || err != nil || calls != 1 {
		t.Fatal("enabled", running, err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.DeviceProxyRunning(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := replace(m.path(journalFile), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeviceProxyRunning(t.Context()); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}
