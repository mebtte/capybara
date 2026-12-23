package proxy

import (
	"errors"
	"os"
	"testing"

	"capybara/internal/doh"
)

func TestDoHOutletLock(t *testing.T) {
	ctx := t.Context()
	m := isolated(t)
	if _, _, err := m.LockDoHOutlets(ctx, nil, true); !errors.Is(err, doh.ErrProxy) {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.root); !os.IsNotExist(err) {
		t.Fatal("读取时创建了代理目录")
	}
	m = installedKernel(t, firstKernel)
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	sub := snapshotState(t, m).Subscriptions[0]
	ids := []string{sub.ID, "g0123456789abcdef"}
	if _, _, err := m.LockDoHOutlets(ctx, ids, true); err != doh.ErrProxy {
		t.Fatal("代理已停用", err)
	}
	urls, release, err := m.LockDoHOutlets(ctx, ids, false)
	if err != nil || len(urls) != 1 || urls[sub.ID] == nil {
		t.Fatal("离线设置核对失败", err)
	}
	release()
	if relayDigest() == "" {
		t.Skip("make dnsrelay 后验证启动")
	}
	submit(t, m, Command{Action: "start", Revision: snapshotState(t, m).Service.Revision})
	cfg := assertKernel(t, m, firstKernel, "", true)
	urls, release, err = m.LockDoHOutlets(ctx, ids, true)
	if err != nil || len(urls) != 1 || urls[sub.ID].String() != doh.ProxyURL(cfg.Secret, sub.ID).String() {
		t.Fatal("认证入口与内核不符", err)
	}
	del := Command{Action: "delete", ID: sub.ID, Revision: sub.Revision}
	if err := m.Execute(ctx, del, nil, nil); err != ErrBusy {
		t.Fatal("保存期间允许删除", err)
	}
	release()
	m.dohReference = func(id string) (bool, error) { return id == sub.ID, nil }
	if err := m.Execute(ctx, del, nil, nil); err == nil {
		t.Fatal("允许删除 DoH 引用的出口")
	}
	if got := snapshotState(t, m).Subscriptions; len(got) != 1 || got[0].ID != sub.ID {
		t.Fatal(got)
	}
	m.dohReference = func(string) (bool, error) { return false, nil }
	submit(t, m, del)
}
