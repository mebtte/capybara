package server

import (
	"fmt"
	"testing"

	"capybara/internal/openwrt"
)

func syncPlanRequest(path, rev, plan string) string {
	body := fmt.Sprintf(`{"action":"schedule","revision":%q,"plan":%s`, rev, plan)
	if path != taskBackupPath {
		body += `,"choices":{}`
	}
	return body + "}"
}

func TestWebDAVSchedule(t *testing.T) {
	f, _ := newBackupAPI(t)
	site := newDavSite(t, nil)
	connection := f.settings(t, davConfig("save", f.settings(t, "").Revision, site.url+"/dav", "admin", davSecret))
	const weekly = `{"kind":"week","time":"20:30","day":0}`
	const hourly = `{"kind":"hour","time":"00:23","day":0}`
	// 多个页面同时打开. 同一任务的过期版本被拒绝, 其余任务仍可以按打开时的版本保存.
	before := map[string]string{}
	for _, path := range []string{rulesSyncPath, outletsSyncPath, hostsSyncPath, taskBackupPath} {
		before[path] = f.status(t, path, "").Revision
	}
	for path, rev := range before {
		s := f.status(t, path, syncPlanRequest(path, rev, weekly))
		if s.ConnectionRevision != connection.Revision || s.Revision == rev || s.Plan != (openwrt.SyncPlan{Kind: "week", Time: "20:30"}) ||
			s.Timezone != "UTC" || s.Enabled || s.Running || s.NextAt != 0 || s.LastAt != 0 {
			t.Fatal(path, s)
		}
		f.send(t, path, syncPlanRequest(path, rev, hourly), 412, nil)
		current := f.status(t, path, "")
		if current.Plan != s.Plan {
			t.Fatal(current)
		}
		f.status(t, path, syncPlanRequest(path, current.Revision, hourly))
	}
	if site.probes.Load() != 0 {
		t.Fatal("editing a plan contacted WebDAV")
	}
	// 关闭时本地变更仅写入本机. 手动运行保留开关和周期.
	f.addRule(t, "offline.example")
	f.h.davTasks.wg.Wait()
	if _, ok := site.files.Load("/dav/proxy-rules.json"); ok {
		t.Fatal("unexpected background upload")
	}
	off := f.status(t, rulesSyncPath, "")
	f.status(t, rulesSyncPath, davCommand("sync", off.Revision))
	f.h.davTasks.wg.Wait()
	site.check(t, "/dav/proxy-rules.json", "offline.example")
	done := f.status(t, rulesSyncPath, "")
	if done.LastAt == 0 || done.Enabled || done.Plan != (openwrt.SyncPlan{Kind: "hour", Time: "00:23"}) {
		t.Fatal(done)
	}
	f.status(t, rulesSyncPath, davCommand("enable", done.Revision))
	f.h.davTasks.wg.Wait()
	on := f.status(t, rulesSyncPath, "")
	if !on.Enabled || on.Plan != done.Plan {
		t.Fatal(on)
	}
	updated := f.status(t, rulesSyncPath, syncPlanRequest(rulesSyncPath, on.Revision, weekly))
	if !updated.Enabled || updated.Plan.Kind != "week" || updated.LastAt != on.LastAt || updated.Running {
		t.Fatal(updated)
	}
	disabled := f.status(t, rulesSyncPath, davCommand("disable", updated.Revision))
	if disabled.Enabled || disabled.Plan != updated.Plan || disabled.LastAt != on.LastAt {
		t.Fatal(disabled)
	}
	next := f.settings(t, davConfig("save", connection.Revision, site.url+"/other", "admin", davSecret))
	f.send(t, rulesSyncPath, davCommand("sync", disabled.Revision), 412, nil)
	if fresh := f.status(t, rulesSyncPath, ""); fresh.ConnectionRevision != next.Revision || fresh.LastAt != 0 || fresh.Plan != disabled.Plan {
		t.Fatal(fresh)
	}
}

func TestWebDAVScheduleInput(t *testing.T) {
	f, _ := newBackupAPI(t)
	f.settings(t, davConfig("save", f.settings(t, "").Revision, "https://example.org/", "admin", davSecret))
	for _, path := range []string{rulesSyncPath, outletsSyncPath, taskBackupPath} {
		rev := f.status(t, path, "").Revision
		for _, bad := range []string{
			"null", "{}", `{"kind":"month","time":"00:00","day":0}`,
			`{"kind":"week","time":"00:00","day":7}`, `{"kind":"week","time":"00:00","day":null}`,
			`{"kind":"week","time":"00:00"}`, `{"kind":"hour","time":"01:00","day":0}`,
			`{"kind":"daily","time":"00:00","day":0,"day":0}`, `{"kind":"daily","time":"00:00","day":0,"cron":"* * * * *"}`,
		} {
			f.send(t, path, syncPlanRequest(path, rev, bad), 400, nil)
		}
	}
	rev := f.status(t, rulesSyncPath, "").Revision
	f.send(t, rulesSyncPath, davCommand("schedule", rev), 400, nil)
	f.send(t, rulesSyncPath, fmt.Sprintf(`{"action":"sync","revision":%q,"choices":{},"plan":{"kind":"daily","time":"12:00","day":0}}`, rev), 400, nil)
	if len(f.device.plans) > 0 {
		t.Fatal(f.device.plans)
	}
}
