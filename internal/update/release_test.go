package update

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

func redirect(url string) *http.Response {
	res := response(http.StatusFound, "")
	res.Header = http.Header{"Location": {url}}
	return res
}

func metadata(content string) string {
	return fmt.Sprintf(`{"tag_name":"1.12.3","draft":false,"prerelease":false,
		"body":"<!-- capybara-upgrade-from:1.12.2 -->\r\nRelease notes","assets":[
		{"name":"other"},
		{"name":"capybara-1.12.3-linux-arm64.tar.gz","state":"uploaded","size":%d,"digest":"sha256:%x",
		"browser_download_url":"https://example.invalid/untrusted"}
	]}`, len(content), sha256.Sum256([]byte(content)))
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		latest, current string
		want            bool
	}{
		{"1.0.0", "", false},
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "1.0.1", false},
		{"2.0.0", "10.1.2", false},
		{"2.0.0", "1.999.99", true},
		{"1.10.0", "1.9.99", true},
		{"1.2.11", "1.2.9", true},
		{"001.02.03", "1.2.3", false},
		{"1.0.1", "unknown", false},
		{"v2.0.0", "1.0.0", false},
		{"2.0.-1", "1.0.0", false},
		{"2.0.1-beta", "1.0.0", false},
		{"2.0", "1.0.0", false},
		{"2.0.0.1", "1.0.0", false},
		{"2.0.0/other", "1.0.0", false},
		{strings.Repeat("0", 256) + ".1.2", "0.0.0", false},
	} {
		if got := Newer(tc.latest, tc.current); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v", tc.latest, tc.current, got)
		}
	}
}

func TestLatestInvalidMetadata(t *testing.T) {
	valid := metadata("abc")
	for _, tc := range []struct{ from, to string }{
		{"1.12.3", "../other"},
		{`"draft":false`, `"draft":true`},
		{`"prerelease":false`, `"prerelease":true`},
		{"arm64", "amd64"},
		{"capybara-1.12.3-", "capybara-1.12.4-"},
		{"capybara-1.12.3-", "capybara-"},
		{"other", "capybara-1.12.3-linux-arm64.tar.gz"},
		{"uploaded", "open"},
		{`"size":3`, `"size":0`},
		{`"size":3`, `"size":67108865`},
		{"digest", "unknown"},
		{"sha256:", "md5:"},
		{"sha256:ba", "sha256:ffz"},
		{"sha256:ba", "sha256:zz"},
		{valid, valid + "{}"},
		{valid, valid + strings.Repeat(" ", maxMetadata)},
	} {
		c := NewClient()
		c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
			return response(http.StatusOK, strings.Replace(valid, tc.from, tc.to, 1)), nil
		})
		if r, err := c.Latest(t.Context()); err != ErrInvalidRelease || r != (Release{}) {
			t.Errorf("replacing %.20q with %.20q: got %+v, %v", tc.from, tc.to, r, err)
		}
	}
}

func TestLatestFailureAndRetry(t *testing.T) {
	c := NewClient()
	for _, tc := range []struct {
		status int
		want   error
	}{
		{404, ErrNoRelease}, {403, ErrRateLimit}, {429, ErrRateLimit},
		{502, ErrNetwork}, {302, ErrNetwork}, {200, nil},
	} {
		calls := 0
		c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
			calls++
			if tc.status == 302 {
				return redirect("https://release-assets.githubusercontent.com/other"), nil
			}
			return response(tc.status, metadata("abc")), nil
		})
		if _, err := c.Latest(t.Context()); err != tc.want || calls != 1 {
			t.Errorf("status %d: got %v after %d requests", tc.status, err, calls)
		}
	}
}

func TestGitHubTimeout(t *testing.T) {
	c := NewClient()
	c.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 0*time.Second)
	defer cancel()
	if _, err := c.Latest(ctx); err != context.DeadlineExceeded {
		t.Fatalf("Latest: %v", err)
	}
	r := Release{Version: "1.2.3", Size: 3}
	if err := c.Download(ctx, r, writeTo(io.Discard), nil); err != context.DeadlineExceeded {
		t.Fatalf("Download: %v", err)
	}
}
