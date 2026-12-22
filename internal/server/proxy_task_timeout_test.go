package server

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

type proxyTimeoutFixture struct {
	proxyFixture
	timeout time.Duration
}

func (f *proxyTimeoutFixture) Execute(ctx context.Context, _ proxy.Command, _ io.Reader, _ func(proxy.Progress)) error {
	if deadline, ok := ctx.Deadline(); ok {
		f.timeout = time.Until(deadline)
	}
	return nil
}

func TestProxyTaskTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, c := newCleanupAPI(t)
		for action, want := range map[string]time.Duration{
			"install":      5*time.Minute + proxy.DownloadTimeout,
			"update":       5*time.Minute + proxy.DownloadTimeout,
			"check-update": 30 * time.Second,
			"repair":       5 * time.Minute,
		} {
			f := &proxyTimeoutFixture{}
			h.proxy = f
			body := `{"action":"` + action + `","revision":"` + openwrt.Revision("proxy") + `"}`
			w := settingRequest(h, c, proxyPath, "POST", body, archiveHeaders)
			synctest.Wait()
			if w.Code != 202 || f.timeout != want {
				t.Errorf("%s: HTTP %d, timeout %s, want 202 and %s", action, w.Code, f.timeout, want)
			}
		}
	})
}
