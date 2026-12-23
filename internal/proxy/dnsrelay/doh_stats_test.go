package dnsrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"testing"

	"capybara/internal/dnsstats/model"
	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

// 通过真实的 DoH 请求和应答校验路径, 仅替换 HTTPS 传输.
type counterTransport func([]byte) []byte

func (reply counterTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	b := reply(body)
	if b == nil {
		return nil, context.DeadlineExceeded
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/dns-message"}},
		Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func statsFixture(t *testing.T, reply counterTransport) (*dohRuntime, func(string, any)) {
	t.Helper()
	dir := t.TempDir()
	d := &dohRuntime{config: dir + "/config.json", active: dir + "/active", dir: dir}
	write := func(path string, data any) {
		t.Helper()
		b, err := json.Marshal(data)
		if err != nil || os.WriteFile(dir+"/new", b, 0600) != nil || os.Rename(dir+"/new", path) != nil {
			t.Fatal(path)
		}
	}
	cfg := doh.Default()
	cfg.Enabled = true
	cfg.Providers = cfg.Providers[:3]
	cfg.Providers[1].Target = "s0123456789abcdef"
	cfg.Providers[2].Target = "g0123456789abcdef"
	write(d.config, struct {
		doh.Config
		Generation string `json:"generation"`
	}{cfg, "config-a"})
	write(d.active, 1)
	write(dir+"/applied", 1)
	write(dir+"/dns.json", map[string]string{"secret": "test"})
	settings, _ := os.Stat(d.config)
	stamp, _ := os.Stat(dir + "/applied")
	for _, i := range []int{1, 2} {
		d.route(i, settings, stamp).client.RegisterProtocol("https", reply)
	}
	return d, write
}

func TestDoHStatsRequests(t *testing.T) {
	d, _ := statsFixture(t, func(b []byte) []byte {
		_, q, _ := question(b)
		b[2] |= 128
		switch q.Name.String() {
		case "missing.example.":
			b[3] = byte(dnsmessage.RCodeNameError)
		case "error.example.":
			b[3] = byte(dnsmessage.RCodeServerFailure)
		case "invalid.example.":
			b[0]++
		case "timeout.example.":
			return nil
		}
		return b
	})
	s := &relayServer{providers: d, resolve: func(context.Context, netip.Addr, []byte) []byte { return nil }}
	local := netip.MustParseAddr("127.0.0.1")
	first, second := netip.MustParseAddr("127.0.1.2"), netip.MustParseAddr("127.0.1.3")
	send := func(peer, dst netip.Addr, name string) {
		s.answer(t.Context(), peer, dst, dnsQuery(t, name, dnsmessage.TypeA))
	}
	before := d.stats()
	send(netip.MustParseAddr("127.0.3.1"), first, "example.com")
	send(netip.MustParseAddr("127.0.3.1"), first, "timeout.example")
	send(netip.MustParseAddr("192.168.1.1"), first, "lan.example")
	send(local, netip.MustParseAddr("127.0.1.1"), "direct.example")
	send(local, first, "example.com")
	send(local, first, "missing.example")
	send(local, first, "error.example")
	send(local, second, "invalid.example")
	send(local, second, "timeout.example")
	s.answer(t.Context(), local, first, []byte{1})
	got := d.stats()
	if before.Generation != "config-a" || before.Epoch == "" || got.Epoch != before.Epoch || len(got.Counters) != 3 ||
		before.Counters[1].Queries != 0 || got.Counters[0].Queries != 0 ||
		got.Counters[1] != (model.DoHCounter{Queries: 3, Errors: 1}) || got.Counters[2] != (model.DoHCounter{Queries: 2, Errors: 2}) {
		t.Fatal(before, got)
	}
}

func TestDoHStatsEpoch(t *testing.T) {
	var onRequest func()
	d, write := statsFixture(t, func(b []byte) []byte {
		onRequest()
		b[2] |= 128
		return b
	})
	local := netip.MustParseAddr("127.0.0.1")
	query := dnsQuery(t, "example.com", dnsmessage.TypeA)
	initial := d.stats()
	onRequest = func() { write(d.dir+"/applied", 2) }
	d.query(t.Context(), local, 1, query)
	if got := d.stats(); got.Epoch != initial.Epoch || got.Counters[1] != (model.DoHCounter{Queries: 1, Errors: 1}) {
		t.Fatal("代理重载使本次查询失败", got)
	}
	config, _ := os.ReadFile(d.config)
	settings, _ := os.Stat(d.config)
	stamp, _ := os.Stat(d.dir + "/applied")
	d.route(1, settings, stamp).client.RegisterProtocol("https", counterTransport(func(b []byte) []byte {
		write(d.config, json.RawMessage(config))
		d.stats()
		return nil
	}))
	d.query(t.Context(), local, 1, query)
	next := d.stats()
	if next.Generation != initial.Generation || next.Epoch == initial.Epoch || next.Counters[1].Queries != 0 {
		t.Fatal("配置重建后计数异常", next)
	}
	restart := &dohRuntime{dir: d.dir, config: d.config, active: d.active}
	if got := restart.stats(); got.Epoch == "" || got.Epoch == next.Epoch || got.Counters[1].Queries != 0 {
		t.Fatal("重启后应有新基线", got)
	}
	write(d.config, "invalid")
	if got := d.stats(); got.Generation != "" || got.Counters != nil {
		t.Fatal(got)
	}
}

func TestDoHStatsConcurrent(t *testing.T) {
	d, _ := statsFixture(t, func([]byte) []byte { return nil })
	local := netip.MustParseAddr("127.0.0.1")
	packet := dnsQuery(t, "timeout.example", dnsmessage.TypeA)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			d.query(t.Context(), local, 1, packet)
			if got := d.stats().Counters[1]; got.Queries != got.Errors {
				t.Error("查询和失败计数应同时更新", got)
			}
		})
	}
	wg.Wait()
	if got := d.stats().Counters[1]; got.Queries != 32 || got.Errors != 32 {
		t.Fatal(got)
	}
}
