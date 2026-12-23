package openwrt

import (
	"context"
	"errors"
	"net/url"
	"os"
	"reflect"
	"slices"
	"testing"

	"capybara/internal/doh"
)

const (
	dohSubscription = "s0123456789abcdef"
	dohGroup        = "g0123456789abcdef"
)

type dohOutletFixture struct {
	ids                    []string
	offline, running, held bool
	missing                string
}

func (f *dohOutletFixture) LockDoHOutlets(_ context.Context, ids []string, running bool) (map[string]*url.URL, func(), error) {
	f.ids, f.running = ids, running
	if f.offline && running {
		return nil, nil, doh.ErrProxy
	}
	out := map[string]*url.URL{}
	for _, id := range ids {
		if id != f.missing {
			// 刻意提供缺少凭据的入口, 让真实预检在本机失败. 服务启动由 fixture 独立模拟.
			out[id] = &url.URL{}
		}
	}
	f.held = true
	return out, func() { f.held = false }, nil
}

func dohProxyCommand(s doh.Status, id string, enabled bool) doh.Command {
	s.Config.Enabled = enabled
	s.Config.Providers = []doh.Provider{{Name: "DNS", URL: "https://dns.example/dns-query", Bootstrap: []string{}, Target: id}}
	return doh.Command{Action: "apply", Config: s.Config, Revision: s.Revision}
}

func (f *dohFixture) checkOutlets(want ...string) {
	f.t.Helper()
	for _, id := range []string{dohSubscription, dohGroup} {
		if used, err := f.DoHUsesOutlet(id); err != nil || used != slices.Contains(want, id) {
			f.t.Fatalf("出口 %s 引用状态 %v, 期望 %v: %v", id, used, want, err)
		}
	}
}

func TestDoHProxyEditAndRetry(t *testing.T) {
	f := newDoHFixture(t, false)
	proxy := &dohOutletFixture{offline: true}
	f.SetDoHProxy(proxy)
	initial := f.status("disabled")
	first := dohProxyCommand(initial, dohSubscription, false)
	second := dohProxyCommand(initial, dohGroup, false)
	if err := f.ApplyDoH(t.Context(), first); err != nil || proxy.held || proxy.running {
		t.Fatal(err, proxy)
	}
	if err := f.ApplyDoH(t.Context(), second); !errors.Is(err, doh.ErrChanged) {
		t.Fatal(err)
	}
	latest := f.status("disabled")
	if latest.Config.Providers[0].Target != dohSubscription || sameDoHResolvers(latest.Config, second.Config) {
		t.Fatal(latest)
	}
	// 另一个编辑器核对新版本后, 同期追加的分域转发仍应保持原样.
	second.Revision = latest.Revision
	const domain = "server=/internal.example/192.168.1.10\n"
	f.write("/etc/dnsmasq.conf", domain)
	if err := f.ApplyDoH(t.Context(), second); err != nil || proxy.held || !slices.Equal(proxy.ids, []string{dohGroup}) {
		t.Fatal(err, proxy)
	}
	if got := f.status("disabled"); got.Revision == latest.Revision || !reflect.DeepEqual(got.Config, second.Config) {
		t.Fatal(got)
	}
	if body, err := os.ReadFile(f.dohPath("/etc/dnsmasq.conf")); err != nil || string(body) != domain {
		t.Fatal(err, string(body))
	}
	f.checkOutlets()
}

func TestDoHProxyAvailability(t *testing.T) {
	f := newDoHFixture(t, false)
	initial := f.status("disabled")
	cmd := dohProxyCommand(initial, dohSubscription, true)
	cmd.Config.Providers = append(cmd.Config.Providers, doh.Provider{
		Name: "备用", URL: "https://backup.example/dns-query", Target: dohSubscription, Bootstrap: []string{"1.1.1.1"},
	})
	proxy := &dohOutletFixture{missing: dohSubscription}
	apply := func(want error) {
		t.Helper()
		if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, want) || proxy.held {
			t.Fatalf("got %v, want %v, proxy %+v", err, want, proxy)
		}
	}
	apply(doh.ErrProxy)
	f.SetDoHProxy(proxy)
	apply(doh.ErrChanged)
	if !proxy.running || !slices.Equal(proxy.ids, []string{dohSubscription}) {
		t.Fatal(proxy)
	}
	proxy.missing, proxy.offline = "", true
	apply(doh.ErrProxy)
	results, err := f.TestDoH(t.Context(), doh.TestRequest{Providers: cmd.Config.Providers})
	if err != nil || len(results) != 2 || results[0].Reason != "proxy" || results[1].Reason != "proxy" {
		t.Fatal(results, err)
	}
	proxy.offline, f.failProbe = false, true
	verify := f.dohVerify
	f.dohVerify = func(ctx context.Context) error {
		if !proxy.held {
			t.Fatal("启用验证期间应持有出口锁")
		}
		return verify(ctx)
	}
	apply(doh.ErrProbe)
	if got := f.status("disabled"); got.Revision != initial.Revision {
		t.Fatal(got)
	}
	f.checkOutlets()
	f.failProbe = false
	apply(nil)
	f.checkOutlets(dohSubscription)
	active := f.status("running")
	cmd.Revision = active.Revision
	cmd.Config.Providers[0].Target = dohGroup
	apply(doh.ErrProbe)
	if f.status("running").Revision != active.Revision || !slices.Equal(proxy.ids, []string{dohGroup, dohSubscription}) {
		t.Fatal("仅更换出口也应经过预检", proxy)
	}
	// 代理离线期间仍可调整回退策略并停用服务. 再次启用时重新核对出口.
	proxy.offline = true
	cmd.Config = active.Config
	cmd.Config.Fallback = false
	apply(nil)
	cmd.Revision = f.status("running").Revision
	cmd.Action, cmd.Config.Enabled = "disable", false
	apply(nil)
	f.checkOutlets()
	saved := f.status("disabled")
	if !reflect.DeepEqual(saved.Config, cmd.Config) {
		t.Fatal(saved)
	}
	cmd.Revision, cmd.Action, cmd.Config.Enabled = saved.Revision, "apply", true
	apply(doh.ErrProxy)
}

func TestDoHProxyInterruptedSwitch(t *testing.T) {
	for _, committed := range []bool{false, true} {
		f := newDoHFixture(t, false)
		f.SetDoHProxy(&dohOutletFixture{})
		cmd := dohProxyCommand(f.status("disabled"), dohSubscription, true)
		if err := f.ApplyDoH(t.Context(), cmd); err != nil {
			t.Fatal(err)
		}
		snapshot, err := f.readDoH(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		before, _ := snapshot.Image.settings()
		cmd.Config.Providers[0].Target = dohGroup
		tx := newDoHTransaction(snapshot, before, cmd.Config, false)
		if err := f.saveDoHTransaction(&tx, ""); err != nil {
			t.Fatal(err)
		}
		// 事务落盘后和配置切换后, 两个出口都可能用于恢复.
		f.checkOutlets(dohSubscription, dohGroup)
		if err := f.activateDoH(t.Context(), tx.Before, tx.After, false); err != nil {
			t.Fatal(err)
		}
		f.checkOutlets(dohSubscription, dohGroup)
		want := dohSubscription
		if committed {
			if err := f.advanceDoH(&tx, true); err != nil {
				t.Fatal(err)
			}
			want = dohGroup
			f.checkOutlets(want)
		} else {
			// 回滚已恢复配置文件, dnsmasq 重载再次失败.
			f.failReload = true
			if err := f.RecoverDoH(t.Context()); !errors.Is(err, doh.ErrStart) {
				t.Fatal(err)
			}
			f.checkOutlets(dohSubscription, dohGroup)
			f.failReload = false
		}
		for range 2 {
			if err := f.RecoverDoH(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.checkOutlets(want)
			if got := f.status("running").Config.Providers[0].Target; got != want {
				t.Fatal(got, want)
			}
		}
	}
}

func TestDoHProxyOfflineDirectEdit(t *testing.T) {
	f := newDoHFixture(t, false)
	f.SetDoHProxy(&dohOutletFixture{offline: true})
	before := dohProxyCommand(f.status("disabled"), dohSubscription, true).Config
	next := before
	next.Providers = append(slices.Clone(before.Providers), doh.Default().Providers[0])
	outlets, release, err := f.lockDoHProxy(t.Context(), before, next)
	if err != nil || len(outlets) != 0 {
		t.Fatal(err)
	}
	release()
	next.Providers[0].Target = dohGroup
	if _, _, err := f.lockDoHProxy(t.Context(), before, next); !errors.Is(err, doh.ErrProxy) {
		t.Fatal("代理停用期间切换了出口", err)
	}
}
