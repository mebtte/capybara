package openwrt

import (
	"io/fs"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
)

type deviceSnapshot struct {
	LAN, WAN    []string
	Ports       map[string]devicePort
	Stations    []deviceStation
	Hints       map[string]string
	Settings    map[string]deviceSettings
	Blocks      []DeviceBlock
	Limits      []DeviceLimit
	ConfigError bool
	Zone        string
	Leases      []deviceLease
	Neighbors   string
}

type devicePort struct {
	MAC                         string
	Up, Wired, Bridge, Wireless bool
	Members                     []string
}

type deviceStation struct {
	MAC, Dev, SSID string
	Frequency      int
	Band           string
	Signal         *int
	Seconds        *uint64
}

// 按无线接口的实时频率 (MHz) 判断频段. 缺少频率时取该接口所属 radio 的配置.
func (s deviceStation) band() string {
	switch {
	case s.Frequency >= 2400 && s.Frequency <= 2500:
		return "2g"
	case s.Frequency >= 4900 && s.Frequency < 5925:
		return "5g"
	case s.Frequency >= 5925 && s.Frequency <= 7125:
		return "6g"
	case s.Frequency == 0 && (s.Band == "2g" || s.Band == "5g" || s.Band == "6g"):
		return s.Band
	}
	return ""
}

type deviceLease struct {
	MAC, Name, IP string
	IPs           []string
}

func (s deviceSnapshot) internalPort(name string) bool {
	p := s.Ports[name]
	if !p.Up || slices.Contains(s.WAN, name) || !(p.Bridge || p.Wired || p.Wireless) {
		return false
	}
	for _, prefix := range []string{"tun", "tap", "wg", "ppp", "veth", "tailscale", "zt", "gre", "vxlan", "ifb", "docker", "br-docker"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

// Linux bridge 的 brforward 按 16 字节记录导出. 端口号拆分为低、高字节,
// brif 下的 port_no 能映射到 DSA 网口和无线接口.
func bridgeEntries(sys fs.FS, bridge string, members []string, visit func(mac, port string)) {
	ports := map[int]string{}
	for _, name := range members {
		data, err := fs.ReadFile(sys, bridge+"/brif/"+name+"/port_no")
		if err != nil {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 0, 16)
		if err == nil && n > 0 {
			ports[int(n)] = name
		}
	}
	data, _ := fs.ReadFile(sys, bridge+"/brforward")
	for ; len(data) >= 16; data = data[16:] {
		port := ports[int(data[6])|int(data[12])<<8]
		if data[7] == 0 && port != "" {
			visit(net.HardwareAddr(data[:6]).String(), port)
		}
	}
}

func (s deviceSnapshot) devices(sys fs.FS) []Device {
	return s.collectDevices(sys, nil)
}

func (s deviceSnapshot) collectDevices(sys fs.FS, scope *deviceEventScope) []Device {
	live := map[string]*Device{}
	blocked := map[string]bool{"": true}
	allowed := map[string]string{}
	bridges := map[string]bool{}
	// brforward 不区分 VLAN. 仅在网桥只承载内网时读取整张转发表.
	shared := map[string]bool{}
	for _, name := range s.WAN {
		parent, _, _ := strings.Cut(name, ".")
		shared[parent] = true
	}
	for _, port := range s.Ports {
		blocked[DeviceMAC(port.MAC)] = true
	}
	for _, name := range s.LAN {
		if !s.internalPort(name) {
			continue
		}
		parent, _, _ := strings.Cut(name, ".")
		allowed[name] = "unknown"
		if s.Ports[parent].Bridge {
			if !shared[parent] && s.internalPort(parent) {
				bridges[parent] = true
			}
		} else if p := s.Ports[name]; p.Wired && !p.Wireless {
			allowed[name] = "wired"
		}
	}
	// 同一关联可能来自 hostapd 和 iwinfo. 无线关联可以早于 DHCP 分配.
	for _, st := range s.Stations {
		mac := DeviceMAC(st.MAC)
		if blocked[mac] || slices.Contains(s.WAN, st.Dev) {
			continue
		}
		allowed[st.Dev] = "wifi"
		d := live[mac]
		if d == nil {
			d = &Device{MAC: mac, Connection: "wifi", Interface: st.Dev, Addresses: []string{}}
			live[mac] = d
		}
		if st.Dev != d.Interface {
			continue
		}
		if st.SSID != "" {
			d.SSID = st.SSID
		}
		if band := st.band(); band != "" && (d.Band == "" || st.Frequency > 0) {
			d.Band = band
		}
		if st.Signal != nil && *st.Signal < 0 {
			d.Signal = st.Signal
		}
		if st.Seconds != nil {
			d.ConnectedSeconds = st.Seconds
		}
	}
	wired := func(port string) bool {
		member := s.Ports[port]
		return s.internalPort(port) && member.Wired && !member.Wireless && allowed[port] != "wifi"
	}
	if scope != nil {
		scope.local, scope.wan = maps.Clone(blocked), s.WAN
		scope.neighbors, scope.online = allowed, live
		scope.wired = make(map[string]bool)
	}
	for name := range bridges {
		if scope != nil {
			for _, port := range s.Ports[name].Members {
				scope.wired[port] = wired(port)
			}
		}
		bridgeEntries(sys, name, s.Ports[name].Members, func(raw, port string) {
			mac := DeviceMAC(raw)
			if blocked[mac] || live[mac] != nil {
				return
			}
			if !wired(port) {
				// 旧无线转发表记录可能在设备离开后保留一段时间.
				blocked[mac] = true
				return
			}
			live[mac] = &Device{MAC: mac, Connection: "wired", Interface: port, Addresses: []string{}}
		})
	}
	s.addresses(live, blocked, allowed)
	devices := make([]Device, 0, len(live))
	for _, d := range live {
		s.Settings[d.MAC].apply(d)
		slices.Sort(d.Addresses)
		devices = append(devices, *d)
	}
	slices.SortFunc(devices, func(a, b Device) int { return strings.Compare(a.MAC, b.MAC) })
	return devices
}
