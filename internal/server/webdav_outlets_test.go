package server

import (
	"context"
	"io"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
)

func (d *davDevice) ProxyOutletSyncSchedule(context.Context) (openwrt.RuleSyncSchedule, error) {
	return d.schedule("sync-proxy-outlets"), nil
}

func (d *davDevice) ProxyOutletSyncEnabled() (bool, error) {
	return d.plans["sync-proxy-outlets"].Enabled, nil
}

func (d *davDevice) ReadOutlets() (proxy.SyncOutlets, error) {
	return d.outlets, nil
}

func (d *davDevice) ApplyOutlets(_ context.Context, rev string, data proxy.SyncOutlets) error {
	if openwrt.Revision(d.outlets) != rev {
		return proxy.ErrChanged
	}
	d.outlets = data
	return nil
}

func TestWebDAVOutletEdits(t *testing.T) {
	site := newDavSite(t, nil)
	f := newDavAPI(t)
	f.settings(t, davConfig("save", f.settings(t, "").Revision, site.url+"/dav", "admin", davSecret))
	const path = "/dav/proxy-outlets.json"
	const sub = "s0123456789abcdef"
	const group = "g0123456789abcdef"
	const link = "https://example.org/subscribe"
	d := f.device
	d.outlets = proxy.SyncOutlets{Subscriptions: []proxy.SyncSubscription{}, Groups: []proxy.SyncGroup{}}
	f.h.proxy = &proxyFixture{action: func(q proxy.Command, _ io.Reader, _ func(proxy.Progress)) error {
		switch q.Action {
		case "subscription":
			d.outlets.Subscriptions = []proxy.SyncSubscription{{ID: sub, Name: q.Name, URL: q.URL}}
		case "group":
			d.outlets.Groups = []proxy.SyncGroup{{ID: group, Name: q.Name, Members: q.Members, Strategy: q.Strategy}}
		case "delete":
			d.outlets.Groups = []proxy.SyncGroup{}
		}
		return nil
	}}
	send := func(action string) {
		s := f.status(t, outletsSyncPath, "")
		f.status(t, outletsSyncPath, davCommand(action, s.Revision))
		f.h.davTasks.wg.Wait()
		if done := f.status(t, outletsSyncPath, ""); done.Running || done.Error != "" {
			t.Fatal(done)
		}
	}
	send("enable")
	f.send(t, proxyPath, `{"action":"subscription","revision":"","name":"订阅","url":"`+link+`"}`, 200, nil)
	f.h.davTasks.wg.Wait()
	site.check(t, path, link)
	f.send(t, proxyPath, `{"action":"group","revision":"","name":"故障转移","strategy":"fallback","members":[{"subscription":"`+sub+`","all":true}]}`, 200, nil)
	f.h.davTasks.wg.Wait()
	site.check(t, path, "故障转移")
	if _, ok := site.files.Load("/dav/proxy-rules.json"); ok {
		t.Fatal("修改代理出口触发了分流规则同步")
	}
	remove := `{"action":"delete","revision":"` + openwrt.Revision(group) + `","id":"` + group + `"}`
	send("disable")
	f.send(t, proxyPath, remove, 200, nil)
	f.h.davTasks.wg.Wait()
	site.check(t, path, group)
	send("sync")
	if s := f.status(t, outletsSyncPath, ""); s.Enabled || s.LastAt == 0 {
		t.Fatal(s)
	}
	if raw, _ := site.files.Load(path); strings.Contains(raw.(string), group) {
		t.Fatal("手动同步未上传本机删除")
	}
}
