package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

func writeTo(dst io.Writer) openPayload {
	return func(int64) (io.Writer, error) { return dst, nil }
}

func TestDownloadCheckedRelease(t *testing.T) {
	data := make([]byte, 128<<10)
	rng := rand.NewPCG(7, 12)
	for i := range data {
		data[i] = byte(rng.Uint64())
	}
	asset := packageAsset(t, string(data), "capybara")
	c := NewClient()
	const cdnURL = "https://release-assets.githubusercontent.com/asset?signature=private"
	c.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if _, ok := r.Context().Deadline(); !ok || r.Method != http.MethodGet || r.Header.Get("User-Agent") == "" {
			t.Fatalf("unexpected request: %+v", r)
		}
		switch r.URL.String() {
		case "https://api.github.com/repos/mebtte/capybara/releases/latest":
			return response(http.StatusOK, metadata(asset)), nil
		case "https://github.com/mebtte/capybara/releases/download/1.12.3/capybara-1.12.3-linux-arm64.tar.gz":
			return redirect(cdnURL), nil
		case cdnURL:
			return response(http.StatusOK, asset), nil
		default:
			t.Fatalf("unexpected request URL: %s", r.URL)
			return nil, nil
		}
	})
	r, err := c.Latest(t.Context())
	if err != nil || r.Version != "1.12.3" || r.Size != int64(len(asset)) {
		t.Fatalf("Latest: %+v, %v", r, err)
	}
	var dst strings.Builder
	var count int
	var last int64
	err = c.Download(t.Context(), r, writeTo(&dst), func(n int64) {
		if n <= last || n > r.Size {
			t.Fatalf("progress: %d -> %d, written %d", last, n, dst.Len())
		}
		last = n
		count++
	})
	if err != nil || dst.String() != string(data) || count < 2 || last != r.Size {
		t.Fatalf("Download: %d/%d, progress %d, %v", dst.Len(), r.Size, count, err)
	}
}

func TestDownloadBlocksRedirects(t *testing.T) {
	c := NewClient()
	release := Release{Version: "1.0.0", Size: 3, digest: sha256.Sum256([]byte("abc"))}
	for _, target := range []string{
		"http://release-assets.githubusercontent.com/file",
		"https://user@release-assets.githubusercontent.com/file",
		"https://release-assets.githubusercontent.com:8080/file",
		"https://release-assets.githubusercontent.com.example.invalid/file",
		"https://127.0.0.1/file",
		"https://github.com/other/repo",
	} {
		calls := 0
		c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
			calls++
			return redirect(target), nil
		})
		if err := c.Download(t.Context(), release, writeTo(io.Discard), nil); err != ErrNetwork || calls != 1 {
			t.Errorf("%q: %d requests, %v", target, calls, err)
		}
	}
}

func packageAsset(t *testing.T, content string, names ...string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		h := &tar.Header{Name: name, Size: int64(len(content)), Mode: 0755}
		if content == "symlink" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, "unrelated", 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := io.WriteString(tw, content); err != nil {
				t.Fatal(err)
			}
		}
	}
	if tw.Close() != nil || gz.Close() != nil {
		t.Fatal("fixture")
	}
	return buf.String()
}

func TestPackageLayout(t *testing.T) {
	valid := packageAsset(t, "binary", "capybara")
	for _, archive := range []string{
		packageAsset(t, ""),
		packageAsset(t, "", "capybara"),
		packageAsset(t, "binary", "../capybara"),
		packageAsset(t, "binary", "/capybara"),
		packageAsset(t, "binary", "capybara-linux-arm64"),
		packageAsset(t, "binary", "capybara", "other"),
		packageAsset(t, "symlink", "capybara"),
		valid + valid, valid[:len(valid)-2], valid + "trailing", "bare binary",
	} {
		if unpack(strings.NewReader(archive), writeTo(io.Discard)) == nil {
			t.Fatalf("accepted invalid package (%d bytes)", len(archive))
		}
	}
}

func TestDownloadFailure(t *testing.T) {
	c := NewClient()
	asset := packageAsset(t, "abc", "capybara")
	release := Release{Version: "1.0.0", Size: int64(len(asset)), digest: sha256.Sum256([]byte(asset))}
	for _, tc := range []struct {
		name, body string
		size       int64
		want       error
	}{
		{"invalid length", asset, release.Size + 1, ErrVerification},
		{"short", asset[:len(asset)-1], -1, ErrVerification},
		{"long", asset + "extra", -1, ErrVerification},
		{"wrong digest", asset, -1, ErrVerification},
		{"interrupted", asset, -1, ErrNetwork},
		{"write failure", asset, -1, ErrStorage},
		{"retry", asset, -1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
				res := response(http.StatusOK, tc.body)
				res.ContentLength = tc.size
				if tc.name == "interrupted" {
					res.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
				}
				return res, nil
			})
			want := release
			if tc.name == "wrong digest" {
				want.digest[0]++
			}
			var dst io.Writer = io.Discard
			if tc.name == "write failure" {
				dst = failingWriter{}
			}
			if err := c.Download(t.Context(), want, writeTo(dst), nil); err != tc.want {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrShortWrite }
