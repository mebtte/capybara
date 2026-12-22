package openwrt

import (
	"bufio"
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

func watchWiFiDevices(ctx context.Context, emit func(DeviceEvent)) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", wifiEventsCode)
	return streamWiFiEvents(ctx, cmd, emit)
}

func streamWiFiEvents(ctx context.Context, cmd *exec.Cmd, emit func(DeviceEvent)) error {
	// 管道随父进程退出而关闭. 即使卡皮巴拉意外终止, 空闲中的监听器也会收到挂断.
	parent, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer parent.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// ubus 初始化和注册也可能卡住. 首次就绪后由 uloop 持续接收事件.
	stop := func() { cmd.Process.Kill() }
	startup := time.AfterFunc(6*time.Second, stop)
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 1024), 1024)
	for scanner.Scan() && ctx.Err() == nil {
		event, ok := parseWiFiEvent(scanner.Bytes())
		if !ok {
			continue
		}
		if event.Kind == DeviceEventsReady {
			startup.Stop()
		}
		emit(event)
	}
	startup.Stop()
	stop()
	cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errUnavailable
}

func parseWiFiEvent(line []byte) (DeviceEvent, bool) {
	var msg struct {
		Kind, MAC, Dev, SSID string
		Frequency            int
	}
	if json.Unmarshal(line, &msg) != nil {
		return DeviceEvent{}, false
	}
	var kind DeviceEventKind
	switch msg.Kind {
	case "ready":
		return DeviceEvent{Kind: DeviceEventsReady}, true
	case "refresh":
		return DeviceEvent{Kind: DeviceRefresh}, true
	case "sta-authorized":
		kind = DeviceWiFiJoin
	case "disassoc":
		kind = DeviceWiFiLeave
	default:
		return DeviceEvent{}, false
	}
	mac := DeviceMAC(msg.MAC)
	if mac == "" || !hostapdInterface.MatchString(msg.Dev) {
		return DeviceEvent{}, false
	}
	if !validSSID(msg.SSID) {
		msg.SSID = ""
	}
	return DeviceEvent{Kind: kind, MAC: mac, Interface: msg.Dev, SSID: msg.SSID,
		Band: deviceStation{Frequency: msg.Frequency}.band()}, true
}
