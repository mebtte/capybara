package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"capybara/internal/dnsrules"
	"golang.org/x/net/dns/dnsmessage"
)

func fixture(t *testing.T) (*Service, func(string), func(string) []byte) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, Socket)
	// macOS 默认测试目录可能接近 Unix 套接字的路径上限.
	if len(path) > 100 {
		temp, err := os.MkdirTemp("", "dr-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Remove(temp) })
		path = filepath.Join(temp, Socket)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{manifest: dir + "/rules", runDir: dir, binary: "test", socket: l, done: make(chan struct{}), enhanced: dir + "/enhanced",
		inspect: func(context.Context) ([]byte, error) {
			return []byte(`{"local":["+.lan","+.corp.example","nas.example"],"ports":[]}`), nil
		},
		apply: func(_ context.Context, next, prev string) error {
			if !strings.Contains(next, "19058 drop") {
				return errors.New("缺少入站保护")
			}
			return nil
		}}
	publish := func(data string) {
		t.Helper()
		if os.WriteFile(dir+"/tmp", []byte(data), 0600) != nil || os.Rename(dir+"/tmp", s.manifest) != nil {
			t.Fatal("发布失败")
		}
	}
	if err := s.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.syncStats()
	go s.serveProxy()
	t.Cleanup(s.Close)
	query := func(name string) []byte {
		h := dnsmessage.Header{ID: 43, RecursionDesired: true, AuthenticData: true}
		q := dnsmessage.Question{Name: dnsmessage.MustNewName(name + "."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
		peer := netip.MustParseAddr("192.0.2.10")
		direct := s.Resolve(peer, h, q)
		if proxied := Proxy(t.Context(), path, peer, h, q, false); !bytes.Equal(direct, proxied) {
			t.Fatalf("不一致 %s: %x / %x", name, direct, proxied)
		}
		return direct
	}
	return s, publish, query
}

func TestRuleService(t *testing.T) {
	s, publish, query := fixture(t)
	if query("ads.example") != nil {
		t.Fatal("空配置")
	}
	m := dnsrules.Manifest{Rules: []dnsrules.Rule{
		{Name: "example", Match: "subdomains", Action: "block", Enabled: true, Remark: "仅在配置页显示"},
		{Name: "www.example", Match: "exact", Action: "allow", Enabled: true},
		{Name: "lan", Match: "suffix", Action: "block", Enabled: true},
		{Name: "img.example", Match: "suffix", Action: "map", IPv4: "192.0.2.4", Enabled: true},
	}}
	data, _ := json.Marshal(m)
	publish(string(data))
	if err := s.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"example", "www.example", "nas.example", "name.corp.example", "NAS.lan", "example.org"} {
		if query(name) != nil {
			t.Fatal("应原样解析", name)
		}
	}
	check := func(name string, code dnsmessage.RCode, answers int) {
		t.Helper()
		var m dnsmessage.Message
		if err := m.Unpack(query(name)); err != nil || m.ID != 43 || !m.Response || !m.RecursionDesired || !m.RecursionAvailable || m.AuthenticData || m.RCode != code || len(m.Answers) != answers {
			t.Fatal(name, m, err)
		}
	}
	check("Ads.Example", dnsmessage.RCodeNameError, 0)
	check("news.www.example", dnsmessage.RCodeNameError, 0)
	check("cdn.img.example", dnsmessage.RCodeSuccess, 1)
	for name, want := range map[string]string{"ads.example": "block", "cdn.img.example": "map", "www.example": "allow", "nas.example": "default", "foo.bar": "default"} {
		got, err := lookup(t.Context(), s.socket.Addr().String(), name, true)
		if err != nil || got.Action != want || got.Remark != "" || (want == "default") != (got.Source == "") {
			t.Fatal("规则来源异常", name, got, err)
		}
	}
	publish("invalid")
	if err := s.refresh(t.Context()); err == nil {
		t.Fatal("无效配置")
	}
	check("ads.example", dnsmessage.RCodeNameError, 0)
	publish("{}")
	before := s.apply
	s.apply = func(context.Context, string, string) error { return errors.New("接口暂不可用") }
	if err := s.refresh(t.Context()); err == nil {
		t.Fatal("加载应该失败")
	}
	check("ads.example", dnsmessage.RCodeNameError, 0)
	s.apply = before
	for range 2 {
		if err := s.refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if query("ads.example") != nil {
		t.Fatal("恢复后应加载新规则")
	}
	if s.Allows(netip.MustParseAddr("203.0.113.8")) || !s.Allows(netip.MustParseAddr("::1")) {
		t.Fatal("来源检测异常")
	}
}

func TestAnswerTypes(t *testing.T) {
	q := dnsmessage.Question{Name: dnsmessage.MustNewName("www.example."), Class: dnsmessage.ClassINET}
	r := dnsrules.Rule{Action: "map", IPv4: "192.0.2.8"}
	for _, tc := range []struct {
		rr dnsmessage.Type
		v6 string
		n  int
	}{
		{dnsmessage.TypeAAAA, "", 0}, {dnsmessage.TypeAAAA, "2001:db8::7", 1},
		{dnsmessage.TypeA, "2001:db8::7", 1}, {dnsmessage.TypeALL, "2001:db8::7", 2},
		{65, "2001:db8::7", 0}, {dnsmessage.TypeTXT, "", 0},
	} {
		q.Type = tc.rr
		r.IPv6 = tc.v6
		var msg dnsmessage.Message
		if msg.Unpack(Answer(dnsmessage.Header{}, q, r)) != nil || msg.RCode != dnsmessage.RCodeSuccess || len(msg.Answers) != tc.n {
			t.Fatal(tc, msg)
		}
		if tc.n == 1 && msg.Answers[0].Header.Type != tc.rr {
			t.Fatal(tc, msg)
		}
	}
}

func TestProxyUnavailable(t *testing.T) {
	dir, err := os.MkdirTemp("", "dns-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(dir)
	path := dir + "/s"
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	q := dnsmessage.Question{Name: dnsmessage.MustNewName("ad.example."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	start := time.Now()
	peer := netip.MustParseAddr("192.0.2.10")
	if Proxy(t.Context(), path, peer, dnsmessage.Header{}, q, false) != nil || time.Since(start) > time.Second {
		t.Fatal("代理查询应有界超时")
	}
	l.Close()
	if Proxy(t.Context(), path, peer, dnsmessage.Header{}, q, false) != nil {
		t.Fatal("服务停用后应沿用原出口")
	}
	if _, err := lookup(t.Context(), path, "ads.example", true); err == nil {
		t.Fatal("服务停用后诊断查询应报告失败")
	}
}

func TestInterfaceFilter(t *testing.T) {
	for _, value := range []string{"lo", "br lan", "eth\n", ";", "wan*"} {
		if _, err := rules([]string{value}); err == nil {
			t.Fatal(value)
		}
	}
	b, err := rules([]string{"br-lan", "br-cbw01234567"})
	if err != nil || strings.Contains(b, "prerouting") || !strings.Contains(b, "tcp dport 53") || !strings.Contains(b, "udp sport set 53") {
		t.Fatal(err, b)
	}
}
