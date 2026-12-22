package openwrt

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 通过私有 ubusd 提供可反复重建的热点. 管道按顺序触发操作, 避免依赖宿主机的无线设备和总线.
const wifiTestAP = `
let loop = require("uloop"), fs = require("fs");
loop.init();
let bus = require("ubus").connect(null, 1);
let ap, id = 0;
let watch = loop.handle(0, function() {
    let cmd = fs.stdin.read(1);
    if (cmd == "+") {
        id++;
        ap = bus.publish("hostapd.phy0-ap0", {
            get_status: {call: function() { return {ssid:"Test" + id, freq:5180}; }}
        });
        if (!ap) die(bus.error());
    } else if (cmd == "-") {
        ap.remove();
    } else if (cmd == "*") {
        let data = {ifname:"phy0-ap0",address:"02:00:00:00:00:AB"};
        for (let kind in ["probe", "auth", "assoc", "sta-authorized", "disassoc"])
            ap.notify(kind, data);
    } else loop.end();
}, loop.ULOOP_READ);
loop.run();
`

func TestDeviceEventsWiFiUbus(t *testing.T) {
	ucode, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	ubusd, err := exec.LookPath("ubusd")
	if err != nil {
		t.Skip("requires ubusd")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	socket := filepath.Join(t.TempDir(), "bus")
	daemon := exec.CommandContext(ctx, ubusd, "-s", socket)
	daemon.Stderr = os.Stderr
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer daemon.Wait()
	defer daemon.Process.Kill()
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("private ubusd failed to start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	command := func(ctx context.Context, code string) *exec.Cmd {
		script := strings.Replace(code, "connect(null,", "connect("+strconv.Quote(socket)+",", 1)
		if script == code {
			t.Fatal("missing socket override")
		}
		cmd := exec.CommandContext(ctx, ucode, "-e", script)
		cmd.Stderr = os.Stderr
		return cmd
	}
	// 模拟卡皮巴拉退出后仅剩监听器, 空闲总线上也要响应输入管道挂断.
	check, end := context.WithTimeout(ctx, 2*time.Second)
	defer end()
	orphan := command(check, wifiEventsCode)
	parent, err := orphan.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	parent.Close()
	out, err := orphan.Output()
	if e, ok := parseWiFiEvent(out); err != nil || !ok || e.Kind != DeviceEventsReady {
		t.Fatalf("parent pipe closed: %v, %s", err, out)
	}
	ap := command(ctx, wifiTestAP)
	input, err := ap.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := ap.Start(); err != nil {
		t.Fatal(err)
	}
	defer ap.Wait()
	defer ap.Process.Kill()

	events := make(chan DeviceEvent, 16)
	done := make(chan error, 1)
	start := func() context.CancelFunc {
		run, stop := context.WithCancel(ctx)
		cmd := command(run, strings.Replace(wifiEventsCode, "interval = 30000", "interval = 50", 1))
		go func() { done <- streamWiFiEvents(run, cmd, func(e DeviceEvent) { events <- e }) }()
		return stop
	}
	expect := func(trigger string, want DeviceEvent) {
		t.Helper()
		if trigger != "" {
			if _, err := io.WriteString(input, trigger); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		case err := <-done:
			t.Fatalf("watch stopped before %+v: %v", want, err)
		case <-time.After(2 * time.Second):
			t.Fatalf("timeout waiting for %+v", want)
		}
	}
	pulse := func(ssid string) {
		t.Helper()
		e := DeviceEvent{Kind: DeviceWiFiJoin, MAC: "02:00:00:00:00:ab", Interface: "phy0-ap0", SSID: ssid, Band: "5g"}
		expect("*", e)
		e.Kind = DeviceWiFiLeave
		expect("", e)
	}
	stop := start()
	expect("", DeviceEvent{Kind: DeviceEventsReady})
	// 先让空总线上的存活检查执行, 无热点时保持监听.
	time.Sleep(120 * time.Millisecond)
	expect("+", DeviceEvent{Kind: DeviceRefresh})
	pulse("Test1")
	expect("-", DeviceEvent{Kind: DeviceRefresh})
	expect("+", DeviceEvent{Kind: DeviceRefresh})
	pulse("Test2")
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// 已有热点在就绪前完成订阅. 总线断开时退出, 上层负责重新连接.
	stop = start()
	defer stop()
	expect("", DeviceEvent{Kind: DeviceEventsReady})
	pulse("Test2")
	daemon.Process.Kill()
	select {
	case err := <-done:
		if !errors.Is(err, errUnavailable) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watch still running after ubus disconnection")
	}
}
