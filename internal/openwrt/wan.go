package openwrt

import (
	"bufio"
	"context"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WANRate 使用路由器视角的字节/秒. 接收对应下载, 发送对应上传.
type WANRate struct {
	Download float64 `json:"download"`
	Upload   float64 `json:"upload"`
}

type wanBytes struct{ rx, tx uint64 }

func (b wanBytes) traffic() *Traffic {
	return &Traffic{Download: b.rx, Upload: b.tx}
}

func readWANBytes(device string) (wanBytes, bool) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return wanBytes{}, false
	}
	defer f.Close()
	return parseWANBytes(f, device)
}

func parseWANBytes(r io.Reader, device string) (wanBytes, bool) {
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		name, data, ok := strings.Cut(lines.Text(), ":")
		if !ok || strings.TrimSpace(name) != device {
			continue
		}
		return parseDeviceBytes(data)
	}
	return wanBytes{}, false
}

// /proc/net/dev 每行依次为 8 项接收统计和 8 项发送统计, 两组的第一项都是累计字节数.
func parseDeviceBytes(data string) (wanBytes, bool) {
	fields := strings.Fields(data)
	if len(fields) < 16 {
		return wanBytes{}, false
	}
	rx, rxErr := strconv.ParseUint(fields[0], 10, 64)
	tx, txErr := strconv.ParseUint(fields[8], 10, 64)
	if rxErr != nil || txErr != nil {
		return wanBytes{}, false
	}
	return wanBytes{rx, tx}, true
}

type wanSampler struct {
	mu     sync.Mutex
	read   func(string) (wanBytes, bool)
	device string
	uptime uint64
	at     time.Time
	last   wanBytes
	value  *WANRate
}

func (s *wanSampler) sample(ctx context.Context, wan Interface) (*WANRate, *Traffic) {
	// 累计值只需一次有效读取. 每个请求保留自己的快照, 等待速率超时时仍能展示累计值.
	var traffic *Traffic
	rate := sampleUsage(ctx, func() (*WANRate, time.Duration) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !wan.Up || wan.Device == "" {
			s.at = time.Time{}
			return nil, 0
		}
		// 仅复用同一条连接的近期读数. 重连或计数回退时从本次读数重新计算.
		same := wan.Device == s.device && wan.Uptime >= s.uptime
		if age := time.Since(s.at); same && age < minSampleInterval {
			traffic = s.last.traffic()
			if s.value != nil {
				return s.value, 0
			}
			return nil, minSampleInterval - age
		}
		curr, ok := s.read(wan.Device)
		if !ok {
			s.at = time.Time{}
			return nil, 0
		}
		// 以两次读取完成的时间为准, 把采集本身的耗时计入间隔.
		now := time.Now()
		prev, elapsed := s.last, now.Sub(s.at)
		s.device, s.uptime, s.last, s.at = wan.Device, wan.Uptime, curr, now
		traffic = curr.traffic()
		if !same || elapsed > maxSampleInterval || curr.rx < prev.rx || curr.tx < prev.tx {
			s.value = nil
			return nil, minSampleInterval
		}
		s.value = &WANRate{
			Download: float64(curr.rx-prev.rx) / elapsed.Seconds(),
			Upload:   float64(curr.tx-prev.tx) / elapsed.Seconds(),
		}
		return s.value, 0
	})
	return rate, traffic
}
