package openwrt

import (
	"context"
	"errors"
	"os/exec"
	"testing"
)

func TestDeviceEventsWiFiParse(t *testing.T) {
	const fields = `"dev":"phy1-ap2","mac":"02:00:00:00:00:AB"`
	for _, line := range []string{
		`{`, `{}`, `{"kind":"probe",` + fields + `}`, `{"kind":"assoc",` + fields + `}`,
		`{"kind":"sta-authorized","dev":"phy1-ap2","mac":"ff:ff:ff:ff:ff:ff"}`,
		`{"kind":"disassoc","dev":"../ap","mac":"02:00:00:00:00:ab"}`,
	} {
		if e, ok := parseWiFiEvent([]byte(line)); ok {
			t.Fatalf("unexpected event %v for %s", e, line)
		}
	}
	want := DeviceEvent{Kind: DeviceWiFiJoin, Interface: "phy1-ap2", MAC: "02:00:00:00:00:ab", SSID: "客厅", Band: "6g"}
	got, ok := parseWiFiEvent([]byte(`{"kind":"sta-authorized","ssid":"客厅","frequency":5955,` + fields + `}`))
	if !ok || got != want {
		t.Fatal(got, ok)
	}
	want.Kind, want.SSID, want.Band = DeviceWiFiLeave, "", ""
	got, ok = parseWiFiEvent([]byte(`{"kind":"disassoc","ssid":"\n",` + fields + `}`))
	if !ok || got != want {
		t.Fatal(got, ok)
	}
}

func TestDeviceEventsWiFiCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `echo '{"kind":"ready"}'; read message`)
	var got DeviceEventKind
	err := streamWiFiEvents(ctx, cmd, func(e DeviceEvent) { got = e.Kind; cancel() })
	if got != DeviceEventsReady || !errors.Is(err, context.Canceled) || cmd.ProcessState == nil {
		t.Fatalf("cancel: %v, %v, %v", got, err, cmd.ProcessState)
	}
}
