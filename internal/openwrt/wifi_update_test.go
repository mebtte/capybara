package openwrt

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestWiFiUpdateValidation(t *testing.T) {
	c := testClient(t)
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "Home"}
	for _, update := range []WiFiUpdate{
		{}, {Radios: []string{}}, {NewSSID: "Guest", Radios: []string{"radio1", "radio1"}},
		{NewSSID: " ", Encryption: "sae"}, {Password: "short"}, {Encryption: "none"},
		{Access: &WiFiUpdateAccess{ExpectedAccess: WiFiAccessSnapshot{Gateway: "::1"}}},
	} {
		if ValidWiFiUpdate(update) || c.UpdateWiFi(t.Context(), ref, update) != ErrInvalidWiFi {
			t.Fatal("accepted invalid WiFi update")
		}
	}
	off := false
	for _, update := range []WiFiUpdate{
		{NewSSID: "Guest"}, {Password: "new-example"}, {Encryption: "sae-mixed"},
		{Radios: []string{"radio0"}}, {Enabled: &off}, {Access: &WiFiUpdateAccess{}},
	} {
		if !ValidWiFiUpdate(update) || c.UpdateWiFi(t.Context(), WiFiRef{}, update) != ErrInvalidWiFi {
			t.Fatal("invalid update or missing reference check")
		}
	}
}

func TestWiFiUpdateTransaction(t *testing.T) {
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "Home"}
	off := false
	original := wifiZone{Gateway: "192.168.240.1", LAN: true, Internet: true}
	for _, tc := range []struct {
		name   string
		want   error
		events string
	}{
		{"save", nil, "check sample commit reload verify"},
		{"stale permissions", ErrWiFiConflict, "check"},
		{"stale shared network", ErrWiFiConflict, "check"},
		{"external change", ErrWiFiConflict, "check sample commit verify"},
		{"reload failure", errUnavailable, "check sample commit reload rollback reload verify"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := WiFiUpdate{
				NewSSID: "Guest", Password: exampleWiFi().Password, Encryption: "sae", Enabled: &off,
				Radios: []string{"radio1", "radio0"},
				Access: &WiFiUpdateAccess{Admin: true, ExpectedAccess: WiFiAccessSnapshot{
					Gateway: original.Gateway, LAN: true, Internet: true,
				}},
			}
			z := testZones{name: testWiFiName, zone: &original}
			if tc.name == "stale permissions" {
				update.Access.ExpectedAccess.Admin = true
			}
			if tc.name == "stale shared network" {
				update.Access.ExpectedAccess = WiFiAccessSnapshot{}
				z = testZones{}
			}
			c := z.fake(t)
			run := c.run
			var events []string
			c.BeforeWiFiCommit = func(context.Context) { events = append(events, "sample") }
			c.run = func(cmd *exec.Cmd) error {
				switch strings.Join(cmd.Args, " ") {
				case "/usr/bin/ucode -e " + wifiWriteCode:
					var change wifiChange
					if json.NewDecoder(cmd.Stdin).Decode(&change) != nil ||
						change.Edit == nil || *change.Edit != (wifiEdit{ref, update.NewSSID, update.Password, "sae"}) ||
						change.Power == nil || *change.Power != (wifiPower{ref, false}) ||
						change.Bands == nil || *change.Bands != ref || !slices.Equal(change.Radios, update.Radios) ||
						change.Toggle == nil || *change.Toggle != ref {
						t.Fatal("missing fields in combined update")
					}
					result := wifiResult{State: "checked", Before: "b2xk", Current: z.name, Internet: true, Zone: z.zone,
						Initial: "previous", Planned: "updated"}
					if change.Check {
						events = append(events, "check")
					} else {
						events = append(events, "commit")
						if change.Expect != result.Before || change.Target != testWiFiName ||
							change.Current != testWiFiName || *z.zone != (wifiZone{Gateway: original.Gateway}) ||
							*change.LAN || *change.Admin || change.Internet {
							t.Fatal("wireless commit must use restrictive policy")
						}
						result.State, result.After = "ok", "bmV3"
						if tc.name == "external change" {
							result.State = "conflict"
						}
					}
					return json.NewEncoder(cmd.Stdout).Encode(result)
				case "/usr/bin/ucode -e " + wifiEditStateCode:
					snapshot := "previous"
					if tc.name == "save" {
						snapshot = "updated"
					}
					return json.NewEncoder(cmd.Stdout).Encode(wifiEditState{Zone: *z.zone, Snapshot: snapshot, Wireless: "d2lmaQ=="})
				case "/usr/bin/ucode -e " + wifiEditRuntimeCode:
					if *z.zone != (wifiZone{Gateway: original.Gateway}) {
						t.Fatal("granted access before checking the AP")
					}
					events = append(events, "verify")
					return json.NewEncoder(cmd.Stdout).Encode(true)
				case "/sbin/wifi reload":
					events = append(events, "reload")
					if tc.name == "reload failure" && !slices.Contains(events, "rollback") {
						return errUnavailable
					}
					return nil
				case "/usr/bin/ucode -e " + wifiRollbackCode:
					events = append(events, "rollback")
					if len(z.changes) != 1 {
						t.Fatal("expected wireless rollback before network rollback")
					}
					return nil
				default:
					return run(cmd)
				}
			}
			err := c.UpdateWiFi(t.Context(), ref, update)
			if err != tc.want || strings.Join(events, " ") != tc.events {
				t.Fatalf("err=%v operations=%v", err, events)
			}
			if strings.HasPrefix(tc.name, "stale") && len(z.changes) != 0 ||
				err != nil && z.zone != nil && *z.zone != original {
				t.Fatal("unexpected access change after failed update")
			}
			if err == nil && *z.zone != (wifiZone{Gateway: original.Gateway, Admin: true}) {
				t.Fatal("missing final policy")
			}
			checkPendingWiFi(t, c, "")
		})
	}
}
