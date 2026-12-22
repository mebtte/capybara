package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"capybara/internal/doh"
)

type dohFixture struct {
	*Client
	t                                           *testing.T
	dns                                         dohUpstream
	running, boot                               bool
	pending, failInstall, failReload, failProbe bool
	installs, restarts                          int
	stoppingChecks                              int
}

func newDoHFixture(t *testing.T, fresh bool) *dohFixture {
	f := &dohFixture{Client: testClient(t), t: t, dns: dohUpstream{Instance: "main", Server: []string{"9.9.9.9"}, ResolvFile: "/tmp/resolv.conf.d/resolv.conf.auto"}}
	f.dohRoot = t.TempDir()
	f.stat = func(path string) (os.FileInfo, error) { return os.Stat(f.dohPath(path)) }
	f.run = f.command
	f.dohVerify = func(ctx context.Context) error {
		if f.failProbe {
			return doh.ErrProbe
		}
		if !f.running || !f.boot || f.dns.ServersFile != dohServers {
			t.Fatal("premature switch")
		}
		return nil
	}
	f.write("/etc/config/dhcp", "config dnsmasq")
	f.write("/usr/bin/apk", "apk")
	f.write("/etc/ssl/certs/ca-certificates.crt", "ca")
	if !fresh {
		f.write(dohBinary, "proxy")
		f.write("/usr/lib/ucode/socket.so", "socket")
	}
	return f
}

func (f *dohFixture) write(name, content string) {
	f.t.Helper()
	path := f.dohPath(name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *dohFixture) command(cmd *exec.Cmd) error {
	args := cmd.Args[1:]
	switch cmd.Path {
	case "/usr/bin/ucode":
		if len(args) != 2 || args[1] != dohDNSCode {
			f.t.Fatal("unrecognized script")
		}
		var change struct{ Before, Next *dohUpstream }
		if err := json.NewDecoder(cmd.Stdin).Decode(&change); err != nil {
			f.t.Fatal(err)
		}
		if f.pending {
			return json.NewEncoder(cmd.Stdout).Encode(map[string]string{"reason": "pending"})
		}
		if change.Next != nil {
			if !reflect.DeepEqual(*change.Before, f.dns) {
				f.t.Fatal("stale commit")
			}
			f.dns = *change.Next
		}
		return json.NewEncoder(cmd.Stdout).Encode(map[string]any{"current": f.dns})
	case "/usr/bin/apk":
		f.installs++
		guard, _ := f.dohRead(stockConfig)
		if _, err := os.Stat(f.dohPath(dohJournal)); err != nil || guard != neutralDoH {
			f.t.Fatal("install guard")
		}
		if f.failInstall {
			return os.ErrPermission
		}
		if slices.Equal(args, []string{"add", "ucode-mod-socket"}) {
			f.write("/usr/lib/ucode/socket.so", "socket")
			return nil
		}
		if slices.Equal(args, []string{"add", "--scripts=no", "https-dns-proxy"}) {
			f.write(dohBinary, "proxy")
			return nil
		}
	case dnsmasqService:
		if args[0] == "running" {
			return nil
		}
		if args[0] == "reload" {
			if f.failReload {
				return os.ErrInvalid
			}
			body := "conf-file=/etc/dnsmasq.conf\n"
			if _, err := os.Stat(f.dohPath("/etc/dnsmasq.conf")); errors.Is(err, os.ErrNotExist) {
				f.write("/etc/dnsmasq.conf", "# default\n")
			}
			if f.dns.ServersFile == dohServers {
				body += "servers-file=" + dohServers + "\nno-resolv\n"
			}
			if f.dns.Strict == "1" {
				body += "strict-order\n"
			}
			if f.dns.All == "1" {
				body += "all-servers\n"
			}
			f.write("/var/etc/dnsmasq.conf.main", body)
			return nil
		}
	case dohService:
		switch args[0] {
		case "enabled":
			if !f.boot {
				return os.ErrNotExist
			}
		case "running":
			if !f.running && f.stoppingChecks > 0 {
				f.stoppingChecks--
				return nil
			}
			if !f.running {
				return os.ErrNotExist
			}
		case "restart":
			s, err := f.dohRead(dohFile)
			cfg, _ := parseDoH(s)
			if err != nil || !cfg.Enabled {
				f.t.Fatal("missing config")
			}
			f.running = true
			f.restarts++
			rows := make([]doh.Result, len(cfg.Providers))
			for i := range rows {
				rows[i].LatencyMs = 2
			}
			data, _ := json.Marshal(doh.Health{Generation: cfg.Generation, CheckedAt: time.Now().Unix(), State: "running", Results: rows})
			f.write(dohHealth, string(data))
		case "enable":
			f.boot = true
			if err := os.MkdirAll(f.dohPath("/etc/rc.d"), 0755); err != nil {
				f.t.Fatal(err)
			}
			for _, name := range []string{dohStartLink, dohStopLink} {
				if err := os.Symlink("../init.d/capybara-doh", f.dohPath(name)); err != nil {
					f.t.Fatal(err)
				}
			}
		case "disable":
			f.boot = false
			for _, name := range []string{dohStartLink, dohStopLink} {
				if err := os.Remove(f.dohPath(name)); err != nil {
					f.t.Fatal(err)
				}
			}
		case "stop":
			if f.dns.ServersFile == dohServers {
				f.t.Fatal("stopped before restoring DNS")
			}
			f.running = false
		default:
			f.t.Fatal(cmd.Args)
		}
		return nil
	}
	f.t.Fatal(cmd.Args)
	return errors.New("unsupported command")
}

func (f *dohFixture) status(want string) doh.Status {
	f.t.Helper()
	s, err := f.DoH(f.t.Context())
	if err != nil || s.State != want {
		f.t.Fatalf("got %s expected %s: %v", s.State, want, err)
	}
	return s
}
