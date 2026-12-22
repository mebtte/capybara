package openwrt

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStatus(t *testing.T) {
	cpu := 25.0
	wifi, devices := 2, 0
	const board = `"board":{"hostname":"OpenWrt","model":"GL-MT6000","release":{"version":"25.12.6"}}`
	for _, tc := range []struct {
		name, output string
		cpuReady     bool
		commandErr   error
		want         System
		wantErr      error
	}{
		{name: "resources and network", cpuReady: true, output: `{
            "board":{"hostname":"Flint","model":"GL-MT6000","kernel":"6.12.1","release":{"version":"25.12.6","target":"mediatek/filogic"}},
            "info":{"uptime":100,"load":[32768,65536,147456],"memory":{"total":1024,"free":32,"available":400},
                "root":{"total":901256,"free":857236,"used":44020,"avail":840852},"tmp":{"total":501812,"used":300}},
            "lan":{"up":true,"proto":"static","device":"eth0","l3_device":"br-lan","uptime":90,
                "ipv4-address":[{"address":"192.168.1.1"},{"address":"192.168.2.1"}]},
            "wan":{"up":true,"proto":"dhcp","device":"eth1","uptime":88,"ipv4-address":[{"address":"203.0.113.7"}]}
        }`, want: System{
			Hostname: "Flint", Model: "GL-MT6000", Version: "25.12.6", Kernel: "6.12.1", Target: "mediatek/filogic",
			Uptime: 100, CPUUsage: &cpu, CPUCores: 2, MemoryTotal: 1024, MemoryFree: 32, MemoryAvailable: 400,
			Disk: &DiskUsage{Total: 901256 * 1024, Used: 44020 * 1024},
			LAN:  Interface{Up: true, Address: "192.168.1.1", Protocol: "static", Device: "br-lan", Uptime: 90},
			WAN: Interface{Up: true, Address: "203.0.113.7", Protocol: "dhcp", Device: "eth1", Uptime: 88,
				Rate: &WANRate{}, Traffic: &Traffic{Download: 1 << 35, Upload: 1234}},
			WiFiCount: &wifi, DeviceCount: &devices,
		}},
		{name: "missing WAN", output: `{` + board + `,"info":{"uptime":2,"memory":{"total":100,"free":10}},"lan":{"up":true},"wan":null}`,
			want: System{Hostname: "OpenWrt", Model: "GL-MT6000", Version: "25.12.6", Uptime: 2, MemoryTotal: 100, MemoryFree: 10, MemoryAvailable: 10, LAN: Interface{Up: true}}},
		{name: "bad optional metrics", output: `{
            "board":{"hostname":"Router","kernel":[],"release":{"version":"25.12.6","target":123}},
            "info":{"uptime":0,"load":[1,"?",3],"memory":{"total":100,"free":20,"available":"unknown"},"root":{"total":100,"used":"?"}},
            "lan":{"up":"?","l3_device":99,"device":"eth0","ipv4-address":[{"address":"::1"}],"uptime":-1},
            "wan":[]
        }`, want: System{Hostname: "Router", Version: "25.12.6", MemoryTotal: 100, MemoryFree: 20, MemoryAvailable: 20, LAN: Interface{Device: "eth0"}}},
		{name: "live system", output: `{` + board + `,"info":{"uptime":12,"memory":{"total":8589934592,"free":52,"available":62}}}`,
			want: System{Hostname: "OpenWrt", Model: "GL-MT6000", Version: "25.12.6", Uptime: 12, MemoryTotal: 8589934592, MemoryFree: 52, MemoryAvailable: 62}},
		{name: "zero values", output: `{` + board + `,"info":{"uptime":0,"memory":{"total":100,"free":0}}}`,
			want: System{Hostname: "OpenWrt", Model: "GL-MT6000", Version: "25.12.6", MemoryTotal: 100}},
		{name: "malformed", output: "!", wantErr: errResponse},
		{name: "missing info", output: `{` + board + `}`, wantErr: errResponse},
		{name: "impossible memory", output: `{` + board + `,"info":{"uptime":1,"memory":{"total":100,"free":101}}}`, wantErr: errResponse},
		{name: "too large", output: strings.Repeat(" ", maxResponse+1), wantErr: errResponse},
		{name: "command failed", commandErr: errors.New("private detail"), wantErr: errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			c.cpu.at = time.Now().Add(-5 * time.Second)
			c.cpu.read = func() (cpuTimes, bool) {
				return cpuTimes{busy: 250, idle: 750, cores: 2}, tc.cpuReady
			}
			c.wan.read = func(device string) (wanBytes, bool) { return wanBytes{rx: 1 << 35, tx: 1234}, device == "eth1" }
			c.run = func(cmd *exec.Cmd) error {
				if len(cmd.Args) == 3 && (cmd.Args[2] == statusWiFiCountCode || cmd.Args[2] == statusDevicesCode) {
					if tc.want.WiFiCount == nil {
						return errUnavailable
					}
					if cmd.Args[2] == statusWiFiCountCode {
						_, err := io.WriteString(cmd.Stdout, "2")
						return err
					}
					_, err := io.WriteString(cmd.Stdout, `{"ports":{"lo":{}}}`)
					return err
				}
				if cmd.Path != "/usr/bin/ucode" || !slices.Equal(cmd.Args, []string{cmd.Path, "-e", statusCode}) || cmd.Stdin != nil || cmd.Stderr != nil {
					t.Fatal("unexpected ucode command")
				}
				if tc.commandErr != nil {
					return tc.commandErr
				}
				_, err := io.WriteString(cmd.Stdout, tc.output)
				return err
			}
			got, err := c.Status(t.Context())
			if !reflect.DeepEqual(got, tc.want) || err != tc.wantErr {
				t.Fatalf("status: %+v, %v", got, err)
			}
		})
	}
}

func TestReadDiskUsage(t *testing.T) {
	for _, tc := range []struct {
		name, root string
		want       *DiskUsage
	}{
		{"empty", `{"total":4,"used":0}`, &DiskUsage{Total: 4096}},
		{"full", `{"total":4,"used":4}`, &DiskUsage{Total: 4096, Used: 4096}},
		{"missing used", `{"total":4}`, nil},
		{"zero total", `{"total":0,"used":0}`, nil},
		{"exceeds total", `{"total":4,"used":5}`, nil},
		{"overflow in bytes", `{"total":18014398509481984,"used":1}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := readDiskUsage([]byte(tc.root)); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("disk usage: %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCanceledStatus(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New().Status(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}
