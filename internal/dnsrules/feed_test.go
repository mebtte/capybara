package dnsrules

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func TestFeedFormats(t *testing.T) {
	rule := func(name, match, action string) Rule {
		return Rule{Name: name, Match: match, Action: action, Enabled: true}
	}
	tests := []struct {
		format, action, data string
		skipped              int
		want                 []Rule
	}{
		{
			"domains", "block", "\ufeff# title\r\nAds.Example.\r\nads.example # comment\n!skip\ncom\n*.example.org\nexample.org##.ad\n", 3,
			[]Rule{rule("ads.example", "exact", "block")},
		},
		{
			"hosts", "block", "127.0.0.1 localhost\n0.0.0.0 ads.example tracker.example # comment\n:: ads.example\n10.0.0.1 ads.example", 1,
			[]Rule{rule("ads.example", "exact", "block"), rule("tracker.example", "exact", "block")},
		},
		{
			"adguard", "block", "[Adblock Plus 2.0]\n||ads.example^\n@@||ok.ads.example^\n||style.example^$third-party\n/regex/\n||ads.example/pixel\nplain.example\n@@||ads.example^\n||ads.example^", 3,
			[]Rule{rule("ads.example", "suffix", "allow"), rule("ok.ads.example", "suffix", "allow"), rule("plain.example", "exact", "block")},
		},
		{
			"dnsmasq", "block", "address=/ads.example/\naddress=/b.example/*.c.example/#\nlocal=/d.example/\nserver=/s.example/\nserver=/google.com/1.2.3.4\nconf-file=/etc/test.conf\naddn-hosts=/private\naddress=/#/0.0.0.0\naddress=/x.example/1.2.3.4", 4,
			[]Rule{rule("ads.example", "suffix", "block"), rule("b.example", "suffix", "block"), rule("c.example", "subdomains", "block"), rule("d.example", "suffix", "block"), rule("s.example", "suffix", "block"), rule("x.example", "suffix", "block")},
		},
		{
			"auto", "allow", "ok.example # note\n@@||assets.example^\n||ad.example^\n127.0.0.1 one.example\naddress=/two.example/::\nexample.com##.ad", 1,
			[]Rule{rule("ad.example", "suffix", "allow"), rule("assets.example", "suffix", "allow"), rule("ok.example", "exact", "allow"), rule("one.example", "exact", "allow"), rule("two.example", "suffix", "allow")},
		},
		{
			"auto", "map", "192.168.1.1 nas.home.\nfd00:0::1\tnas.home\naddress=/assets.home/192.168.1.2\n||x.example^\nlocal=/y.example/\nexample.com", 3,
			[]Rule{{Name: "assets.home", Match: "suffix", Action: "map", IPv4: "192.168.1.2", Enabled: true}, {Name: "nas.home", Match: "exact", Action: "map", IPv4: "192.168.1.1", IPv6: "fd00::1", Enabled: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.format+"-"+tt.action, func(t *testing.T) {
			got, ignored, err := parseFeed(t.Context(), strings.NewReader(tt.data), tt.format, tt.action)
			if err != nil || ignored != tt.skipped || !slices.Equal(got, tt.want) {
				t.Fatalf("结果 %#v, 忽略 %d, 错误 %v", got, ignored, err)
			}
			if _, _, err := EncodeFeed(got); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFeedRejectsPartialUpdates(t *testing.T) {
	for _, data := range []string{
		"", "! only comments\n", "1.1.1.1 a.example\n2.2.2.2 a.example", "100::1%eth0 a.example",
		"127.0.0.1 a.example\n<!doctype html>", "127.0.0.1 a.example\n\x00",
		"127.0.0.1 a.example\n" + strings.Repeat("x", 65536),
	} {
		if got, _, err := parseFeed(t.Context(), strings.NewReader(data), "auto", "map"); err == nil || got != nil {
			t.Fatal("采用了无效的订阅", got)
		}
	}
	broken := io.MultiReader(strings.NewReader("a.example\n"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if got, _, err := parseFeed(t.Context(), broken, "domains", "block"); err == nil || got != nil {
		t.Fatal("采用了截断的订阅")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := parseFeed(ctx, strings.NewReader("ad.example"), "auto", "block"); !errors.Is(err, context.Canceled) {
		t.Fatal("已取消", err)
	}
}

func TestFeedDecompressedLimit(t *testing.T) {
	chunk := "#" + strings.Repeat("z", 4094) + "\n"
	source := io.MultiReader(strings.NewReader("a.example\n"), strings.NewReader(strings.Repeat(chunk, maxFeedBytes/len(chunk))))
	if rows, _, err := parseFeed(t.Context(), source, "domains", "block"); rows != nil || !errors.Is(err, errFeedSize) {
		t.Fatal("超限内容被采用", rows, err)
	}
}
