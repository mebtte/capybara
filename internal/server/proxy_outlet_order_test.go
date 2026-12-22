package server

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

func TestProxyGroupOrder(t *testing.T) {
	testProxyOutletOrder(t, "group-order", "g2", "g1")
}

func TestProxySubscriptionOrder(t *testing.T) {
	testProxyOutletOrder(t, "subscription-order", "s2", "s1")
}

func testProxyOutletOrder(t *testing.T, name, first, second string) {
	t.Helper()
	h, _, cookie := newCleanupAPI(t)
	rev := openwrt.Revision("proxy")
	action := fmt.Sprintf(`{"action":%q,"revision":%q`, name, rev)
	request := action + fmt.Sprintf(`,"ids":[%q,%q]}`, first, second)
	var saved int
	h.proxy = &proxyFixture{action: func(q proxy.Command, _ io.Reader, progress func(proxy.Progress)) error {
		if q.Action != name || progress != nil || !slices.Equal(q.IDs, []string{first, second}) {
			t.Fatal(q)
		}
		if q.Revision != rev {
			return proxy.ErrChanged
		}
		saved++
		return nil
	}}
	if w := settingRequest(h, nil, proxyPath, "POST", request, archiveHeaders); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := settingRequest(h, cookie, proxyPath, "POST", request, nil); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct {
		body string
		want int
	}{
		{action + `}`, 400},
		{action + `,"ids":null}`, 400},
		{action + `,"ids":[]}`, 400},
		{action + `,"ids":[1,2]}`, 400},
		{strings.Replace(request, `"ids":`, `"ids":[],"ids":`, 1), 400},
		{strings.Replace(request, `}`, `,"name":"test"}`, 1), 400},
		{strings.Replace(request, rev, "", 1), 400},
		{strings.Replace(request, rev, openwrt.Revision("old"), 1), 412},
		{request, 200},
	} {
		if w := settingRequest(h, cookie, proxyPath, "POST", tc.body, archiveHeaders); w.Code != tc.want {
			t.Fatal(tc, w.Code, w.Body)
		}
	}
	if saved != 1 {
		t.Fatal(saved)
	}
}
