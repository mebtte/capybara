package openwrt

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"capybara/internal/doh"
)

func TestDoHInitialProvidersAndSavedSelection(t *testing.T) {
	f := newDoHFixture(t, false)
	initial := f.status("disabled")
	var names []string
	for _, p := range initial.Config.Providers {
		names = append(names, p.Name)
	}
	want := []string{"阿里 DNS", "腾讯 DNSPod", "360 安全 DNS", "Cloudflare", "Google", "Quad9", "AdGuard DNS"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("initial providers: %v", names)
	}
	// 已保存的两家列表代表用户的选择, 升级后按原样回读.
	saved := initial.Config
	saved.Providers = saved.Providers[:2]
	if err := f.ApplyDoH(t.Context(), doh.Command{Action: "apply", Revision: initial.Revision, Config: saved}); err != nil {
		t.Fatal(err)
	}
	if got := f.status("disabled").Config; !reflect.DeepEqual(got, saved) {
		t.Fatalf("saved providers: %v", got.Providers)
	}
}

func TestDoHInstallEditAndDisable(t *testing.T) {
	f := newDoHFixture(t, true)
	original := f.dns
	status := f.status("missing")
	if !status.Config.Fallback || f.installs > 0 {
		t.Fatal(status)
	}
	cmd := doh.Command{Action: "apply", Config: status.Config, Revision: status.Revision}
	cmd.Config.Enabled = true
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrChanged) || f.installs != 0 {
		t.Fatal(err)
	}
	cmd.Action = "install"
	f.failInstall = true
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrInstall) {
		t.Fatal(err)
	}
	if file, _ := f.dohRead(stockConfig); file != "" {
		t.Fatal(file)
	}
	f.failInstall = false
	if err := f.ApplyDoH(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	status = f.status("running")
	if !reflect.DeepEqual(f.dns, original.encrypted("auto")) || f.installs != 3 {
		t.Fatal(f.dns)
	}
	cmd = doh.Command{Action: "apply", Config: status.Config, Revision: status.Revision}
	cmd.Config.Strategy = "ordered"
	cmd.Config.Fallback = false
	if err := f.ApplyDoH(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	cmd.Config.Strategy = "parallel"
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrChanged) {
		t.Fatal(err)
	}
	cmd.Revision = f.status("running").Revision
	if err := f.ApplyDoH(t.Context(), cmd); err != nil || f.dns.All != "1" || f.dns.Strict != "0" {
		t.Fatal(f.dns, err)
	}
	f.running = false
	cmd.Action = "repair"
	cmd.Revision = f.status("stopped").Revision
	if err := f.ApplyDoH(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	cmd.Revision = f.status("running").Revision
	cmd.Action, cmd.Config.Enabled = "disable", false
	// procd 已收到 stop, 仍有代理处理在途请求.
	f.stoppingChecks = 2
	if err := f.ApplyDoH(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if f.status("disabled").Config.Fallback || f.boot || f.running || !reflect.DeepEqual(f.dns, original) {
		t.Fatal(f.dns)
	}
}

func TestDoHRecovery(t *testing.T) {
	f := newDoHFixture(t, false)
	original := f.dns
	initial := f.status("disabled")
	cmd := doh.Command{Action: "apply", Config: initial.Config, Revision: initial.Revision}
	cmd.Config.Enabled = true
	f.failProbe = true
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrProbe) {
		t.Fatal(err)
	}
	if f.status("disabled").Revision != initial.Revision || !reflect.DeepEqual(f.dns, original) {
		t.Fatal("rollback")
	}
	// 模拟重载和第一次恢复同时中断. 重启后保留独立管理员改动, 复核后再完成恢复.
	f.failReload = true
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrRecovery) {
		t.Fatal(err)
	}
	f.status("pending")
	if err := f.RecoverDoH(t.Context()); err == nil {
		t.Fatal("interruption lost")
	}
	f.failReload = false
	f.dns.Server = []string{"8.8.8.8"}
	if err := f.RecoverDoH(t.Context()); !errors.Is(err, doh.ErrConflict) || f.dns.Server[0] != "8.8.8.8" {
		t.Fatal(err, f.dns)
	}
	f.dns = original
	for range 2 {
		if err := f.RecoverDoH(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if f.status("disabled").Revision != initial.Revision {
		t.Fatal("incomplete recovery")
	}
}

func TestDoHInterruptionAndCommittedCleanup(t *testing.T) {
	for _, committed := range []bool{false, true} {
		f := newDoHFixture(t, false)
		snap, err := f.readDoH(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		settings, _ := snap.Image.settings()
		next := settings.Config
		next.Enabled = true
		tx := newDoHTransaction(snap, settings, next, false)
		if err := f.saveDoHTransaction(&tx, ""); err != nil {
			t.Fatal(err)
		}
		if committed {
			if err := f.activateDoH(t.Context(), tx.Before, tx.After, false); err != nil {
				t.Fatal(err)
			}
			if err := f.advanceDoH(&tx, true); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := f.dohPublish(dohFile, "", tx.After.Files[dohFile]); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.RecoverDoH(t.Context()); err != nil {
			t.Fatal(err)
		}
		if f.running != committed || f.boot != committed {
			t.Fatal(committed)
		}
		if _, err := os.Stat(f.dohPath(dohJournal)); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestDoHConflictAndStaleVersion(t *testing.T) {
	f := newDoHFixture(t, false)
	state := f.status("disabled")
	f.dns.Server = []string{"8.8.8.8"}
	cmd := doh.Command{Action: "apply", Config: state.Config, Revision: state.Revision}
	cmd.Config.Enabled = true
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrChanged) {
		t.Fatal(err)
	}
	cmd.Revision = f.status("disabled").Revision
	f.pending = true
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrPending) {
		t.Fatal(err)
	}
	f.pending = false
	f.write(dohService, "user settings")
	f.status("conflict")
	if err := f.ApplyDoH(t.Context(), cmd); !errors.Is(err, doh.ErrConflict) || f.restarts != 0 {
		t.Fatal(err)
	}
}

func TestDoHHealthAndFallbackPreference(t *testing.T) {
	f := newDoHFixture(t, false)
	initial := f.status("disabled")
	config := initial.Config
	config.Enabled = true
	if err := f.ApplyDoH(t.Context(), doh.Command{Action: "apply", Revision: initial.Revision, Config: config}); err != nil {
		t.Fatal(err)
	}
	healthy := f.status("running")
	health := *healthy.Health
	health.State = "fallback"
	for i := range health.Results {
		health.Results[i] = doh.Result{Reason: "timeout"}
	}
	save := func() {
		body, _ := json.Marshal(health)
		f.write(dohHealth, string(body))
	}
	save()
	fallback := f.status("fallback")
	if fallback.Revision != healthy.Revision {
		t.Fatal("health changed version")
	}
	health.Generation = Revision("old")
	save()
	f.status("stopped")
	health.Generation = Revision(config)
	save()
	// 故障期间允许收紧回退策略, 保留全部上游及原始 DNS.
	config.Fallback = false
	f.failProbe = true
	if err := f.ApplyDoH(t.Context(), doh.Command{Action: "apply", Revision: fallback.Revision, Config: config}); err != nil {
		t.Fatal(err)
	}
	if f.status("running").Config.Fallback {
		t.Fatal("strict setting lost")
	}
}

func TestDoHResolverIdentity(t *testing.T) {
	a, b := doh.Default(), doh.Default()
	b.Providers[0], b.Providers[1] = b.Providers[1], b.Providers[0]
	b.Providers[0].Name = "preferred"
	if !sameDoHResolvers(a, b) {
		t.Fatal("rename or reorder should keep upstream identity")
	}
	b.Providers[0].Bootstrap = []string{"1.1.1.1"}
	if sameDoHResolvers(a, b) {
		t.Fatal("changed bootstrap")
	}
}

func TestDoHInterruptedPreparation(t *testing.T) {
	f := newDoHFixture(t, true)
	snapshot, err := f.readDoH(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	old, _ := snapshot.Image.settings()
	next := old.Config
	next.Enabled = true
	tx := newDoHTransaction(snapshot, old, next, true)
	if err := f.saveDoHTransaction(&tx, ""); err != nil {
		t.Fatal(err)
	}
	f.write(stockConfig, neutralDoH)
	if err := f.RecoverDoH(t.Context()); err != nil {
		t.Fatal(err)
	}
	if body, _ := f.dohRead(stockConfig); body != "" || f.installs > 0 {
		t.Fatal(body, f.installs)
	}
	f.status("missing")
}

func TestDoHDisableWithMissingComponents(t *testing.T) {
	f := newDoHFixture(t, false)
	settings := f.status("disabled")
	original := f.dns
	settings.Config.Enabled = true
	if err := f.ApplyDoH(t.Context(), doh.Command{Action: "apply", Config: settings.Config, Revision: settings.Revision}); err != nil {
		t.Fatal(err)
	}
	f.write("/etc/dnsmasq.conf", "server=1.1.1.1\n")
	f.status("mismatch")
	for _, name := range []string{dohService, dohBinary} {
		if err := os.Remove(f.dohPath(name)); err != nil {
			t.Fatal(err)
		}
	}
	settings = f.status("missing")
	settings.Config.Enabled = false
	err := f.ApplyDoH(t.Context(), doh.Command{Action: "disable", Config: settings.Config, Revision: settings.Revision})
	if body, _ := os.ReadFile(f.dohPath("/etc/dnsmasq.conf")); string(body) != "server=1.1.1.1\n" {
		t.Fatal("external include changed")
	}
	if err != nil || f.boot || f.running || !reflect.DeepEqual(f.dns, original) {
		t.Fatal(err, f.dns)
	}
}
