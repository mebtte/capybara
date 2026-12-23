package dnsrules

import (
	"os"
	"strings"
	"testing"
)

func TestPresetValidation(t *testing.T) {
	ids := map[string]bool{}
	for _, s := range Presets() {
		if !s.Preset || s.Enabled || s.UpdateHours != 24 || s.Target != "" || ids[s.ID] || ValidateSubscription(s) != nil {
			t.Fatal(s)
		}
		ids[s.ID] = true
		s.Target, s.Enabled, s.UpdateHours = "g0123456789abcdef", true, 0
		if err := ValidateSubscription(s); err != nil {
			t.Fatal(err)
		}
		s.URL = "https://other.example/file"
		if ValidateSubscription(s) == nil {
			t.Fatal("接受修改过地址的预置订阅")
		}
	}
}

func TestSubscriptionValidation(t *testing.T) {
	s := Subscription{Name: "示例", URL: "https://feed.example/ads?key=token", Format: "adguard", Action: "block", UpdateHours: 12}
	if err := ValidateSubscription(s); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*Subscription){
		func(s *Subscription) { s.Preset = true },
		func(s *Subscription) { s.ID = Presets()[0].ID },
		func(s *Subscription) { s.Target = "https://other.example" },
		func(s *Subscription) { s.Name = "\n" },
		func(s *Subscription) { s.Name = strings.Repeat("字", 65) },
		func(s *Subscription) { s.Action = "map" },
		func(s *Subscription) { s.Action = "proxy" },
		func(s *Subscription) { s.Format = "yaml" },
		func(s *Subscription) { s.UpdateHours = -1 },
	} {
		bad := s
		edit(&bad)
		if ValidateSubscription(bad) == nil {
			t.Fatal(bad)
		}
	}
	for _, u := range []string{"file:///proc", "http://localhost/a", "http://router.lan/a", "https://192.168.1.1", "http://127.0.0.1", "http://100.64.0.1", "http://[::1]", "https://[::ffff:127.0.0.1]", "https://[fe80::1%25eth0]", "http://x.example:0", "http://x.example:65536", "http://x.example:", "http://x.example#frag", "https://user:pass@x.example/", "http://x.example/with spaces"} {
		s.URL = u
		if err := ValidateSubscription(s); err == nil {
			t.Fatal(u)
		}
	}
}

// 在能访问各预置源的开发机上手动验证在线格式, 常规测试使用内存样例.
func TestPresetDownloads(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_DNS_FEEDS") != "1" {
		t.Skip("设置 CAPYBARA_TEST_DNS_FEEDS=1 验证在线订阅")
	}
	for _, s := range Presets() {
		t.Run(s.ID, func(t *testing.T) {
			s.Enabled = true
			rules, skipped, err := Fetch(t.Context(), nil, s)
			if err != nil || len(rules) == 0 {
				t.Fatal(err)
			}
			t.Logf("%s 有效 %d, 忽略 %d", s.Name, len(rules), skipped)
			measureFeed(t, rules)
		})
	}
}
