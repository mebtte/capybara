package webdav

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckWriters(t *testing.T) {
	prefix := LockCopy.prefix(Hosts)
	own := prefix + strings.Repeat("a", 32) + ".json"
	other := prefix + strings.Repeat("b", 32) + ".json"
	const listing = `<D:multistatus xmlns:D="DAV:">%s</D:multistatus>`
	entry := func(path string) string {
		return "<D:response><D:href>" + path + "</D:href></D:response>"
	}
	mine := entry("/a%20b/" + own)
	for _, tc := range []struct {
		name string
		code int
		body string
		want error
	}{
		{"single", 207, fmt.Sprintf(listing, mine+entry("/a%20b/unrelated")), nil},
		{"two", 207, fmt.Sprintf(listing, mine+entry("https://example.org/a%20b/"+other)), errWriteLock},
		{"missing", 207, fmt.Sprintf(listing, entry("/a%20b/"+other)), errRead},
		{"partial", 207, fmt.Sprintf(listing, mine+`<D:response><D:href>/a%20b/</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response>`), errListing},
		{"truncated", 207, `<D:multistatus xmlns:D="DAV:">` + mine, errListing},
		{"denied", 403, "private", errListing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "PROPFIND" || r.URL.EscapedPath() != "/a%20b/" || r.Header.Get("Depth") != "1" {
					t.Error(r.Method, r.URL, r.Header.Get("Depth"))
				}
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			cfg := Config{Address: srv.URL + "/a%20b/"}
			if err := cfg.checkWriters(t.Context(), prefix, own); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
