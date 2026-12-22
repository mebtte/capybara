package server

import (
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func pendingCleanups(t *testing.T, a *api) []store.DeviceCleanup {
	t.Helper()
	jobs, err := a.db.DeviceCleanups(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestDeviceCleanupRetention(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, r, c := newCleanupAPI(t)
		ctx := t.Context()
		const plain = "02:00:00:00:00:10"
		const blocked = "02:00:00:00:00:11"
		const active = "02:00:00:00:00:12"
		// 按固定的 180 天验证边界, 刚满期限时保留, 超过一秒后才清理.
		before := time.Now().Add(-180 * 24 * time.Hour).Unix()
		r.blocked = []openwrt.DeviceBlock{{MAC: blocked, Note: "guest"}}
		r.deviceNames[blocked] = "guest"
		r.deviceIPs[blocked] = "192.168.1.15"
		r.devices = []openwrt.Device{{MAC: active, Connection: "wired"}}
		history := []store.DeviceHistory{
			{MAC: deviceNameMAC, LastSeen: before - 1},
			{MAC: otherMAC, LastSeen: before},
			{MAC: plain, LastSeen: before - 2},
			{MAC: blocked, LastSeen: before - 100, Connection: "wifi", SSID: "guest"},
			{MAC: active, LastSeen: before - 1},
		}
		if err := a.db.RecordDeviceHistory(ctx, history); err != nil {
			t.Fatal(err)
		}
		r.invalid = true
		if a.expireDevices(ctx) || len(historyRows(t, a)) != 5 {
			t.Fatal("unverified block list")
		}
		r.invalid = false
		if !a.expireDevices(ctx) || len(pendingCleanups(t, a)) != 1 || r.writes != 0 {
			t.Fatal("initial sweep")
		}
		if got := historyRows(t, a); len(got) != 4 || got[plain].MAC != "" || got[otherMAC].LastSeen != before {
			t.Fatal("retention boundary", got)
		}
		time.Sleep(initialRetry)
		synctest.Wait()
		rows := listDevices(t, a, c)
		if len(rows) != 3 || !rows[0].Online || rows[0].MAC != active || rows[1].MAC != otherMAC || rows[2].MAC != blocked ||
			!rows[2].Blocked || rows[2].ForgetRevision != "" || rows[2].SSID != "guest" || rows[2].FixedIP != "192.168.1.15" ||
			rows[2].Hostname != "guest" || r.writes != 3 || len(pendingCleanups(t, a)) != 0 {
			t.Fatal(rows, r.writes, pendingCleanups(t, a))
		}
		if !a.expireDevices(ctx) || len(historyRows(t, a)) != 2 || r.writes != 3 {
			t.Fatal("repeated sweep")
		}
	})
}

func TestDeviceCleanupRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, r, c := newCleanupAPI(t)
		ctx := t.Context()
		seen := time.Now().Add(-time.Hour).Unix()
		if err := a.db.RecordDeviceHistory(ctx, []store.DeviceHistory{{MAC: deviceNameMAC, LastSeen: seen}}); err != nil {
			t.Fatal(err)
		}
		phone := listDevices(t, a, c)[0]
		r.failIP = true
		forget(t, a, c, phone, 424)
		if jobs := pendingCleanups(t, a); len(jobs) != 1 || jobs[0].Hostname != "" || jobs[0].IP == "" || r.writes != 1 {
			t.Fatal("missing checkpoint", jobs)
		}
		// 首次中断后确认已完成的名称步骤. 后台再次失败, 保留原任务直到恢复.
		time.Sleep(initialRetry)
		synctest.Wait()
		if tasks := a.recoveryStatus().Tasks; len(tasks) != 1 || tasks[0].ID != "device-cleanup" || tasks[0].State != "waiting" {
			t.Fatal(tasks)
		}
		a.history.edits.Lock()
		r.failIP = false
		a.history.edits.Unlock()
		time.Sleep(initialRetry * 2)
		synctest.Wait()
		if len(pendingCleanups(t, a)) != 0 || len(historyRows(t, a)) != 0 || r.writes != 3 || len(a.recoveryStatus().Tasks) != 0 {
			t.Fatal("recovery incomplete", r.writes, a.recoveryStatus())
		}
	})
}

func TestDeviceCleanupProtectInterveningChanges(t *testing.T) {
	for _, change := range []string{"blocked", "connected", "edited", "interrupted", "reconfirm"} {
		t.Run(change, func(t *testing.T) {
			a, r, c := newCleanupAPI(t)
			ctx := t.Context()
			job := store.DeviceCleanup{MAC: deviceNameMAC, Hostname: "phone", IP: r.deviceIPs[deviceNameMAC], Upload: 1024, Download: 2048}
			if ok, err := a.db.BeginDeviceCleanup(ctx, job); err != nil || !ok {
				t.Fatal(ok, err)
			}
			switch change {
			case "blocked":
				r.blocked = []openwrt.DeviceBlock{{MAC: deviceNameMAC}}
			case "connected":
				r.devices = []openwrt.Device{{MAC: deviceNameMAC, Connection: "wired"}}
			case "edited":
				r.deviceNames[deviceNameMAC] = "external"
			case "interrupted", "reconfirm":
				// UCI 已提交第一步, SQLite 仍保留提交前的版本.
				r.deviceNames[deviceNameMAC] = ""
			}
			if change == "reconfirm" {
				forget(t, a, c, listDevices(t, a, c)[0], 204)
			} else {
				a.AdoptSystemConfig(ctx)
			}
			if change == "edited" {
				if tasks := a.recoveryStatus().Tasks; len(tasks) != 1 || tasks[0].State != "blocked" || r.writes != 0 {
					t.Fatal(tasks)
				}
				forget(t, a, c, listDevices(t, a, c)[0], 204)
			} else if tasks := a.recoveryStatus().Tasks; len(tasks) != 0 {
				t.Fatal(tasks)
			}
			if jobs := pendingCleanups(t, a); len(jobs) != 0 {
				t.Fatal(jobs)
			}
			switch change {
			case "blocked", "connected":
				if r.writes != 0 || r.deviceNames[deviceNameMAC] != "phone" || r.deviceIPs[deviceNameMAC] == "" {
					t.Fatal("protected device changed")
				}
			case "interrupted", "reconfirm":
				if r.writes != 2 || r.recoveries == 0 || len(listDevices(t, a, c)) != 0 {
					t.Fatal(r.writes, r.recoveries)
				}
			}
		})
	}
}

func TestDeviceCleanupSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newHandler(t, &fakeRouter{}).(*api)
		defer a.WaitForSetup()
		before := time.Now().Add(-deviceRetention).Unix()
		if err := a.db.RecordDeviceHistory(t.Context(), []store.DeviceHistory{
			{MAC: deviceNameMAC, LastSeen: before - 1}, {MAC: otherMAC, LastSeen: before + 2*int64(deviceCheckInterval/time.Second)},
		}); err != nil {
			t.Fatal(err)
		}
		stop := a.StartDeviceHistory(t.Context())
		defer stop()
		synctest.Wait()
		time.Sleep(2 * deviceCheckInterval)
		synctest.Wait()
		if rows := historyRows(t, a); len(rows) != 1 || rows[otherMAC].LastSeen == 0 {
			t.Fatal(rows)
		}
		time.Sleep(12 * time.Hour)
		synctest.Wait()
		if rows := historyRows(t, a); len(rows) != 1 {
			t.Fatal("early sweep", rows)
		}
		time.Sleep(12 * time.Hour)
		synctest.Wait()
		if rows := historyRows(t, a); len(rows) != 0 {
			t.Fatal("daily sweep", rows)
		}
	})
}
