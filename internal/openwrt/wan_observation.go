package openwrt

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// WANObservation 使用内核的启动标识和接口索引区分设备重建与单纯改名.
type WANObservation struct {
	At      time.Time
	BootID  string
	Device  string
	IfIndex int
	Traffic Traffic
	Up      bool
}

// WANObservation 供整点和启停时采样, 仅查询 WAN 和路由器本地时间.
func (c *Client) WANObservation(ctx context.Context) (WANObservation, error) {
	return c.wanObservation(ctx, os.DirFS("/"), readWANBytes)
}

func (c *Client) wanObservation(ctx context.Context, root fs.FS, read func(string) (wanBytes, bool)) (WANObservation, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var raw statusBuffer
	cmd := exec.CommandContext(ctx, "/bin/ubus", "call", "network.interface.wan", "status")
	cmd.Stdout = &raw
	if c.run(cmd) != nil {
		return WANObservation{}, errUnavailable
	}
	// 必须由 ubus 明确报告 up=false 才算有效的离线快照.
	var status struct {
		Up *bool `json:"up"`
	}
	if json.Unmarshal(raw, &status) != nil || status.Up == nil {
		return WANObservation{}, errResponse
	}
	wan := readInterface(json.RawMessage(raw))
	at, err := c.LocalTime(ctx)
	if err != nil {
		return WANObservation{}, err
	}
	o, err := wanIdentity(root, at, wan)
	if err != nil || !o.Up {
		return o, err
	}
	// 两次读取接口索引夹住计数读取, 同名接口重建时丢弃本次样本.
	value, ok := read(o.Device)
	if !ok {
		return WANObservation{}, errUnavailable
	}
	index, err := wanIndex(root, o.Device)
	if err != nil || index != o.IfIndex {
		return WANObservation{}, errUnavailable
	}
	o.Traffic = Traffic{Download: value.rx, Upload: value.tx}
	return o, nil
}

// WANStatusObservation 复用状态页已读取的收发计数, 整点采样另行更新持久基准.
func WANStatusObservation(at time.Time, wan Interface) (WANObservation, error) {
	o, err := wanIdentity(os.DirFS("/"), at, wan)
	if err != nil || !o.Up {
		return o, err
	}
	if wan.Traffic == nil {
		return WANObservation{}, errUnavailable
	}
	o.Traffic = *wan.Traffic
	return o, nil
}

func readBootID(root fs.FS) (string, error) {
	raw, err := fs.ReadFile(root, "proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", errUnavailable
	}
	id := strings.TrimSpace(string(raw))
	if !bootIDPattern.MatchString(id) {
		return "", errResponse
	}
	return id, nil
}

func wanIdentity(root fs.FS, at time.Time, wan Interface) (WANObservation, error) {
	boot, err := readBootID(root)
	if err != nil {
		return WANObservation{}, err
	}
	o := WANObservation{At: at, BootID: boot, Up: wan.Up}
	if wan.Up {
		o.Device = wan.Device
		o.IfIndex, err = wanIndex(root, wan.Device)
		if err != nil {
			return WANObservation{}, err
		}
	}
	return o, nil
}

func wanIndex(root fs.FS, name string) (int, error) {
	if !fs.ValidPath(name) || len(name) > 15 || name == "." || strings.ContainsAny(name, "/:\x00 \n\t") {
		return 0, errResponse
	}
	raw, err := fs.ReadFile(root, "sys/class/net/"+name+"/ifindex")
	if err != nil {
		return 0, errUnavailable
	}
	index, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 32)
	if err != nil || index <= 0 {
		return 0, errResponse
	}
	return int(index), nil
}
