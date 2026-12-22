package openwrt

import (
	"io"
	"os/exec"
	"slices"
	"testing"
	"testing/fstest"
	"time"
)

func wanObservationClient(t *testing.T, status string) (*Client, fstest.MapFS) {
	t.Helper()
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		var output string
		switch {
		case slices.Equal(cmd.Args, []string{"/bin/ubus", "call", "network.interface.wan", "status"}):
			if status == "" {
				return errUnavailable
			}
			output = status
		case slices.Equal(cmd.Args, []string{"/bin/date", "+%Y-%m-%dT%H:%M:%S%z"}):
			output = "2026-12-23T00:00:02+0800"
		default:
			t.Fatalf("unexpected command %v", cmd.Args)
		}
		_, err := io.WriteString(cmd.Stdout, output)
		return err
	}
	return c, fstest.MapFS{
		"proc/sys/kernel/random/boot_id":  {Data: []byte(testBootID + "\n")},
		"sys/class/net/pppoe-wan/ifindex": {Data: []byte("16\n")},
	}
}

func TestWANObservation(t *testing.T) {
	for _, raw := range []string{
		`{"up":true,"device":"eth1","l3_device":"pppoe-wan"}`,
		`{"up":true,"device":"pppoe-wan"}`,
		`{"up":false,"device":"eth1"}`,
	} {
		c, root := wanObservationClient(t, raw)
		reads := 0
		o, err := c.wanObservation(t.Context(), root, func(dev string) (wanBytes, bool) {
			reads++
			return wanBytes{rx: 777, tx: 888}, dev == "pppoe-wan"
		})
		if err != nil || o.BootID != testBootID || o.At.Format(time.RFC3339) != "2026-12-23T00:00:02+08:00" {
			t.Fatal(o, err)
		}
		if raw == `{"up":false,"device":"eth1"}` {
			if o.Up || o.IfIndex != 0 || reads != 0 {
				t.Fatal(o, reads)
			}
		} else if !o.Up || o.IfIndex != 16 || o.Device != "pppoe-wan" || o.Traffic != (Traffic{Download: 777, Upload: 888}) || reads != 1 {
			t.Fatal(o, reads)
		}
	}
}

func TestWANObservationUnavailable(t *testing.T) {
	for _, status := range []string{"", "null", "{}", "!", `{"up":"no"}`, `{"up":true}`, `{"up":true,"device":"../eth1"}`} {
		c, root := wanObservationClient(t, status)
		if _, err := c.wanObservation(t.Context(), root, nil); err == nil {
			t.Fatalf("accepted %q", status)
		}
	}
	const valid = `{"up":true,"device":"pppoe-wan"}`
	c, root := wanObservationClient(t, valid)
	const index = "sys/class/net/pppoe-wan/ifindex"
	for _, value := range []string{"-1", "0", "x", "17"} {
		root[index].Data = []byte("16")
		_, err := c.wanObservation(t.Context(), root, func(string) (wanBytes, bool) {
			root[index].Data = []byte(value)
			return wanBytes{}, true
		})
		if err == nil {
			t.Fatalf("accepted replaced interface %q", value)
		}
	}
	if _, err := c.wanObservation(t.Context(), root, func(string) (wanBytes, bool) { return wanBytes{}, false }); err == nil {
		t.Fatal("accepted missing counters")
	}
	root["proc/sys/kernel/random/boot_id"].Data = []byte("bad")
	if _, err := c.wanObservation(t.Context(), root, nil); err == nil {
		t.Fatal("accepted invalid boot id")
	}
}
