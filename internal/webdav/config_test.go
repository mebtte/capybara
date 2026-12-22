package webdav

import "testing"

func TestNormalize(t *testing.T) {
	for raw, want := range map[string]string{
		" https://example.com/dav ":      "https://example.com/dav/",
		"http://[::1]:8081":              "http://[::1]:8081/",
		"https://example.com/a%20b/%23/": "https://example.com/a%20b/%23/",
	} {
		c := Config{raw, "用户", " :p@ss# "}
		got, err := c.Normalize()
		if err != nil || got != (Config{want, c.Username, c.Password}) {
			t.Fatalf("Normalize(%q) = %#v, %v", raw, got, err)
		}
		if again, err := got.Normalize(); err != nil || again != got {
			t.Fatalf("Normalize changed saved config: %#v, %v", again, err)
		}
	}
	for _, address := range []string{
		"", "/dav", "ftp://server/", "http:///dav", "http://me:p@server/", "http://@server/",
		"http://server/dav?", "http://server/dav?a=1", "http://server/dav#",
		"http://server:0", "http://server:", "http://server:65536/", "http://server/dav/%0A",
		"http://server/%2e%2e/path", "http://server/./path", "http://server/dir%5Cdir",
	} {
		if _, err := (Config{Address: address}).Normalize(); err == nil {
			t.Errorf("accepted %q", address)
		}
	}
	for _, c := range []Config{
		{Username: "bad:name"}, {Password: "orphan"}, {Username: "me", Password: "bad\n"},
	} {
		c.Address = "https://example.com/"
		if _, err := c.Normalize(); err == nil {
			t.Errorf("accepted %#v", c)
		}
	}
}
