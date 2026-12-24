package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	filter "capybara/internal/dnsrules/runtime"
	"capybara/internal/layout"
)

func TestDeployService(t *testing.T) {
	p := platform{root: t.TempDir()}
	for _, dir := range []string{filter.Root, filter.Dir, "/etc/rc.d", "/etc/init.d", "/lib/upgrade/keep.d"} {
		if err := os.MkdirAll(p.path(dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(p.path(name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filter.Root+"/config.json", "preserved")
	write(filter.Root+"/rules", "{}")
	program := "relay-1"
	p.relay = func() (string, []byte, error) {
		body := []byte(program)
		return digestOf(body), body, nil
	}
	var actions []string
	running, crash := false, true
	p.invoke = func(_ context.Context, action string) error {
		actions = append(actions, action)
		switch action {
		case "running":
			if !running {
				return os.ErrNotExist
			}
		case "restart", "reload":
			if crash {
				return errors.New("simulated interruption")
			}
			running = true
			digest, _, _ := p.relay()
			v, err := filter.Stamp(p.path(filter.Root+"/rules"), "relay-"+digest)
			if err != nil {
				return err
			}
			write(filter.Dir+"/ready", v)
		case "enable":
			for _, path := range []string{start, stop} {
				if err := os.Symlink("../init.d/capybara-dns", p.path(path)); err != nil {
					return err
				}
			}
		case "disable":
			for _, path := range []string{start, stop} {
				if err := os.Remove(p.path(path)); err != nil {
					return err
				}
			}
		case "stop":
			running = false
			os.Remove(p.path(filter.Dir + "/ready"))
		default:
			t.Fatal(action)
		}
		return nil
	}
	apply := func(enabled bool) {
		t.Helper()
		if err := p.apply(t.Context(), enabled); err != nil {
			t.Fatal(err, actions)
		}
		n, err := p.links()
		if err != nil || enabled != running || enabled != (n == 2) {
			t.Fatal(n, running, actions, err)
		}
	}
	apply(false)
	if len(actions) != 0 {
		t.Fatal(actions)
	}
	for range 2 {
		if p.apply(t.Context(), true) == nil {
			t.Fatal("启动中断应回报失败")
		}
	}
	crash = false
	apply(true)
	if !layout.TrustedLink(p.path(service), p.path(layout.AssetTarget(service))) {
		t.Fatal("启动入口需要指向安装目录中的脚本")
	}
	actions = nil
	write(filter.Root+"/rules", `{"rules":[]}`)
	apply(true)
	if !slices.Contains(actions, "reload") || slices.Contains(actions, "restart") {
		t.Fatal(actions)
	}
	old, _, _ := p.relay()
	actions = nil
	program = "relay-2"
	apply(true)
	if !slices.Contains(actions, "restart") {
		t.Fatal(actions)
	}
	if _, err := os.Lstat(p.path(filter.Root + "/relay-" + old)); !os.IsNotExist(err) {
		t.Fatal("旧版本清理失败", err)
	}
	apply(false)
	apply(false)
	apply(true)
	if data, _ := os.ReadFile(p.path(filter.Root + "/config.json")); string(data) != "preserved" {
		t.Fatal("本地配置被覆盖")
	}
	for _, name := range []string{service, keep} {
		data, err := os.ReadFile(p.path(name))
		if err != nil || !strings.Contains(string(data), filter.Root) || strings.Contains(string(data), "capybara-proxy") {
			t.Fatal(name, err)
		}
		if name == keep {
			paths := strings.Fields(string(data))
			for _, item := range []string{layout.DNS + "/", layout.LegacyDNS, service, layout.AssetTarget(service), start, stop, keep} {
				if !slices.Contains(paths, item) {
					t.Fatal("固件保留清单缺少", item)
				}
			}
		}
	}
	// 管理员变更后再次确认会报告冲突, 保留当前服务与脚本.
	write(service, "custom script")
	if err := p.apply(t.Context(), false); !errors.Is(err, ErrConflict) || !running {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p.path(service)); string(got) != "custom script" {
		t.Fatal(string(got))
	}
}

func TestPublishConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry")
	if err := os.Symlink("/missing", path); err != nil {
		t.Fatal(err)
	}
	if err := publish(path, 0755, nil, []byte("content")); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if dst, _ := os.Readlink(path); dst != "/missing" {
		t.Fatal(dst)
	}
}
