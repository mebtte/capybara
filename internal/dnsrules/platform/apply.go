package platform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	filter "capybara/internal/dnsrules/runtime"
	"capybara/internal/proxy"
)

type platform struct {
	root   string
	invoke func(context.Context, string) error
	relay  func() (string, []byte, error)
}

func (p platform) path(name string) string { return filepath.Join(p.root, name) }

func Apply(ctx context.Context, enabled bool) error {
	p := platform{root: "/", relay: proxy.DNSRelayBinary, invoke: func(ctx context.Context, action string) error {
		return exec.CommandContext(ctx, service, action).Run()
	}}
	return p.apply(ctx, enabled)
}

func (p platform) apply(ctx context.Context, enabled bool) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	old, err := read(p.path(service), 0755)
	if err != nil {
		return err
	}
	prev, err := installed(old)
	if err != nil {
		return err
	}
	count, err := p.links()
	if err != nil {
		return err
	}
	if prev != "" {
		existing, e := read(p.path(filter.Root+"/relay-"+prev), 0700)
		if e != nil || existing != nil && digestOf(existing) != prev {
			return ErrConflict
		}
	}
	if !enabled {
		if prev == "" {
			return nil
		}
		if count == 0 && p.invoke(ctx, "running") != nil {
			if _, e := os.Lstat(p.path(filter.Dir + "/ready")); os.IsNotExist(e) {
				return ctx.Err()
			}
		}
		if err := p.invoke(ctx, "stop"); err != nil {
			return err
		}
		if err := p.boot(ctx, count, false); err != nil {
			return err
		}
		return p.wait(ctx, "")
	}
	digest, data, err := p.relay()
	if err != nil {
		return err
	}
	bin := filter.Root + "/relay-" + digest
	want, err := filter.Stamp(p.path(filter.Root+"/rules"), bin)
	if err != nil || want == "" {
		return ErrConflict
	}
	if err := publish(p.path(bin), 0700, nil, data); err != nil {
		return err
	}
	if err := publish(p.path(keep), 0644, nil, []byte(backup)); err != nil {
		return err
	}
	if err := publish(p.path(service), 0755, old, script(digest)); err != nil {
		return err
	}
	if err := p.boot(ctx, count, true); err != nil {
		return err
	}

	// 仅更换程序时重启. 热加载后要求进程已读入此次发布的清单版本.
	action := "restart"
	active, err := read(p.path(filter.Dir+"/ready"), 0600)
	if err != nil {
		return err
	}
	if prev == digest && strings.HasPrefix(string(active), filepath.Base(bin)+" ") && p.invoke(ctx, "running") == nil {
		action = "reload"
	}
	if err := p.invoke(ctx, action); err != nil {
		return err
	}
	if err := p.wait(ctx, want); err != nil {
		return err
	}
	if prev != "" && prev != digest {
		file := p.path(filter.Root + "/relay-" + prev)
		if old, err := read(file, 0700); err == nil && old != nil && digestOf(old) == prev {
			if err = os.Remove(file); err != nil {
				return err
			}
			return syncDir(filepath.Dir(file))
		}
	}
	return nil
}

func (p platform) boot(ctx context.Context, n int, enabled bool) error {
	want, action := 0, "disable"
	if enabled {
		want, action = 2, "enable"
	}
	if n == want {
		return nil
	}
	if err := p.invoke(ctx, action); err != nil {
		return err
	}
	if actual, err := p.links(); err != nil || actual != want {
		return ErrConflict
	}
	return syncDir(p.path("/etc/rc.d"))
}

func (p platform) wait(ctx context.Context, want string) error {
	for {
		data, err := read(p.path(filter.Dir+"/ready"), 0600)
		if err != nil {
			return err
		}
		if string(data) == want && (p.invoke(ctx, "running") == nil) == (want != "") && ctx.Err() == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("等待 DNS 规则服务确认超时, 请核对 19058 端口和 nftables")
		case <-time.After(100 * time.Millisecond):
		}
	}
}
