package meter

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSelectedNodesProvider(t *testing.T) {
	input := `defaults: &base
  type: ss
  server: 192.0.2.1
  port: 443
  password: "0123"
  plugin-opts: { mode: websocket, tls: true }
proxies:
  - { <<: *base, name: "港 + 1" }
  - { <<: *base, name: "港 + 1", password: duplicate }
  - { name: "  🇨🇳  ", type: http, server: local }
  - { name: "  ", type: http }
  - { name: "bad\nline", type: http }
  - { name: "bad\uFFFD", type: http }
  - { name: 12, type: http }
  - { name: no-type }
  - { type: ss }
extra: hidden
`
	for _, kind := range []string{"Direct", "reject", "Reject-Drop", "PASS", "dns", "rematch"} {
		input = strings.Replace(input, "extra: hidden", fmt.Sprintf("  - { name: %q, type: %q }\nextra: hidden", kind, kind), 1)
	}
	result := selectedNodes([]byte(input))
	if len(result) != 2 || result["  🇨🇳  "] == nil {
		t.Fatalf("unexpected nodes %s", result)
	}
	data := result["港 + 1"]
	if bytes.Contains(data, []byte("hidden")) || bytes.Contains(data, []byte("duplicate")) {
		t.Fatalf("unexpected fields %s", data)
	}
	var doc struct {
		Proxies []map[string]any `json:"proxies"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || len(doc.Proxies) != 1 {
		t.Fatal(string(data), err)
	}
	p := doc.Proxies[0]
	if p["name"] != "港 + 1" || p["password"] != "0123" || p["type"] != "ss" || p["plugin-opts"].(map[string]any)["tls"] != true {
		t.Fatal(p)
	}
	second := selectedNodes(data)
	if !bytes.Equal(second["港 + 1"], data) {
		t.Fatal("JSON roundtrip", string(data))
	}
	indented := []byte("  items: &list [{name: alpha, type: http}]\n  proxies: *list\n")
	if selectedNodes(indented)["alpha"] == nil {
		t.Fatal("indented alias list")
	}
}

func TestSelectedNodesLimits(t *testing.T) {
	max := strings.Repeat("国", 256)
	if len(selectedNodes([]byte(fmt.Sprintf("proxies: [{name: %q, type: ss}]", max)))) != 1 {
		t.Fatal("256-rune name")
	}
	cases := [][]byte{
		nil,
		[]byte("not valid yaml: ["),
		[]byte("proxies: {type: ss}"),
		[]byte("proxies: []"),
		[]byte("proxies: [{name: alpha, type: ss}]\nproxies: []"),
		[]byte(fmt.Sprintf("proxies: [{name: %q, type: ss}]", max+"x")),
		[]byte("proxies: [{name: bad\xff, type: ss}]"),
		[]byte("proxies: [&loop {name: test, type: ss, config: *loop}]"),
		[]byte("defaults: &large " + strings.Repeat("x", 1<<20) + "\nproxies: [{name: A, type: ss, options: [" + strings.Repeat("*large,", 10) + "]}]"),
		[]byte("ss://test@server:443#" + strings.Repeat("x", nodeCacheLimit)),
		[]byte("ss://test@server:443#%ff"),
		[]byte("ss://test@server:443#x%00"),
		[]byte("ss://test@server:443#x%0a"),
		[]byte("ss://test@server:443#%20"),
		[]byte("vmess://YWJj"),
		[]byte("unknown://host#test"),
	}
	for i, in := range cases {
		if got := selectedNodes(in); got != nil {
			t.Errorf("case %d produced %d nodes", i, len(got))
		}
	}
}

func TestSelectedNodesShareLinks(t *testing.T) {
	std := base64.StdEncoding.EncodeToString
	urlSafe := base64.RawURLEncoding.EncodeToString
	links := map[string]string{
		"有 空格+1":           "vless://uuid@example.org:443?security=tls#%E6%9C%89%20%E7%A9%BA%E6%A0%BC+1",
		"SS":               "ss://YWVzLTI1Ni1nY206cGFzcw==@example.org:1234#SS",
		"HTTP":             "https://user@example.org:8443#HTTP",
		"example.org:1080": "socks5://example.org:1080",
		"hy2":              "hy2://password@example.org:111,222#hy2",
		"VM":               "vmess://" + std([]byte(`{"ps":"VM","id":"xyz","add":"example.org"}`)),
		"VM link":          "vmess://id@example.org:443#VM%20link",
		"SSR":              "ssr://" + urlSafe([]byte("example.org:443:origin:aes-128-gcm:plain:cHdk/?remarks="+urlSafe([]byte("SSR")))),
	}
	var lines []string
	for _, line := range links {
		lines = append(lines, line)
	}
	raw := []byte(strings.Join(lines, "\r\n") + "\r\nss://other@bad.test:1443#SS\n")
	for i, data := range [][]byte{raw, []byte(std(raw)), []byte(urlSafe(raw)), []byte(base64.RawStdEncoding.EncodeToString(raw))} {
		got := selectedNodes(data)
		if len(got) != len(links) {
			t.Fatalf("case %d: got %s", i, got)
		}
		for name, link := range links {
			if string(got[name]) != link {
				t.Errorf("case %d, %s: got %q", i, name, got[name])
			}
		}
	}
}
