package openwrt

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"

	"capybara/internal/store"
)

func TestSetTimezoneCron(t *testing.T) {
	old := zoneSetting{"Asia/Shanghai", "CST-8"}
	next := zoneSetting{"Europe/London", londonRule}
	plan := store.DefaultRebootPlan()
	plan.Enabled = true
	reboot := cronBlock(plan)
	archive := archiveCommand.line(store.DefaultPath) + "\n"
	sample := sampleCommand.line(store.DefaultPath) + "\n"
	active := cronState{running: true, enabled: true}
	manual := cronState{running: true}
	for _, tc := range []struct {
		name, task string
		before     cronState
		late       bool
		want       error
	}{
		{"reboot plan", reboot, active, false, nil},
		{"archive only", archive, active, false, nil},
		{"hourly sample", sample, active, false, nil},
		{"both traffic jobs", archive + sample, active, false, nil},
		{"delayed restart", reboot, active, true, nil},
		{"stopped manually", reboot, cronState{enabled: true}, false, nil},
		{"disabled", archive, cronState{}, false, nil},
		{"running manually", reboot, manual, false, nil},
		{"rollback", reboot, active, false, ErrCronStopped},
		{"rollback archive only", archive, active, false, ErrCronStopped},
		{"rollback hourly sample", sample, active, false, ErrCronStopped},
		{"rollback manual start", reboot, manual, true, ErrCronStopped},
		{"retry recovery", reboot, active, false, ErrTimezonePending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestCron(t)
			s.cronState = tc.before
			body := "# user task\n17 2 * * * /usr/bin/other\n" + tc.task
			if err := os.WriteFile(s.path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			c := s.client
			c.timezoneCronPath = s.path
			c.timezoneRecoveryPath = t.TempDir() + "/recovery"
			state := mockCronZone(t, s, old, next, tc.late)

			// restart 已停止旧进程, 启动新进程时才失败. 恢复必须等到原时区重新生效.
			blocked := tc.want == ErrTimezonePending
			s.fail = func(action string) bool {
				if !tc.before.running || (len(s.changes) == 1 && action != "restart") {
					t.Fatalf("unexpected cron actions: %v", s.changes)
				}
				want := next
				if len(s.changes) > 1 {
					want = old
				}
				if !state.Active || state.zoneSetting != want {
					t.Fatalf("%s in wrong timezone: %+v", action, state)
				}
				if tc.want != nil && (len(s.changes) == 1 || blocked) {
					s.running = false
					return true
				}
				return false
			}
			ctx := t.Context()
			if err := c.SetTimezone(ctx, Revision(old), next.Name); !errors.Is(err, tc.want) {
				t.Fatalf("SetTimezone: %v, want %v, actions=%v", err, tc.want, s.changes)
			}
			if blocked {
				if err := c.RecoverTimezone(ctx); err == nil || s.running {
					t.Fatalf("failed recovery: %v, actions=%v", err, s.changes)
				}
				blocked = false
				if err := c.RecoverTimezone(ctx); err != nil {
					t.Fatal(err)
				}
			}
			want := next
			if tc.want != nil {
				want = old
			}
			if !state.Active || state.zoneSetting != want || s.cronState != tc.before {
				t.Fatalf("zone=%+v, cron=%+v, actions=%v", state, s.cronState, s.changes)
			}
			if tc.before.running && len(s.changes) == 0 || tc.want == nil && len(s.changes) > 1 {
				t.Fatalf("unexpected cron actions: %v", s.changes)
			}
			if data, err := os.ReadFile(s.path); err != nil || string(data) != body {
				t.Fatalf("changed crontab: %s, %v", data, err)
			}
			n := len(s.changes)
			if err := c.RecoverTimezone(ctx); err != nil || len(s.changes) != n {
				t.Fatalf("repeated recovery: %v, actions=%v", err, s.changes)
			}
		})
	}
}

func mockCronZone(t *testing.T, s *testCron, old, next zoneSetting, late bool) *zoneState {
	t.Helper()
	state := &zoneState{zoneSetting: old, Active: true, Zones: map[string]string{old.Name: old.Rule, next.Name: next.Rule}}
	c := s.client
	cron := c.run
	polls := 0
	c.run = func(cmd *exec.Cmd) error {
		switch {
		case cmd.Path == cronService:
			// procd 接受重启后, 首次运行状态查询仍显示停止.
			if polls > 0 && cmd.Args[1] == "running" {
				polls--
				s.running = polls == 0
			}
			err := cron(cmd)
			if late && err == nil && (cmd.Args[1] == "restart" || cmd.Args[1] == "start") {
				s.running, polls = false, 2
			}
			return err
		case slices.Equal(cmd.Args, []string{"/etc/init.d/system", "reload"}):
			state.Active = true
			return nil
		case slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", zoneReadCode}):
			return json.NewEncoder(cmd.Stdout).Encode(state)
		case slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", zoneWriteCode}):
			var update [2]zoneSetting
			if err := json.NewDecoder(cmd.Stdin).Decode(&update); err != nil {
				t.Fatal(err)
			}
			if update[1] == state.zoneSetting {
				return nil
			}
			if update[0] != state.zoneSetting {
				t.Fatalf("unexpected timezone update: %+v", update)
			}
			state.zoneSetting, state.Active = update[1], false
			return nil
		}
		t.Fatal("unexpected command", cmd.Args)
		return nil
	}
	return state
}
