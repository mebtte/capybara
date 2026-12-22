package openwrt

import (
	"encoding/binary"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

type networkDeviceLink struct {
	name        string
	up, running bool
	master      uint32
}

type networkDeviceLinks map[int32]networkDeviceLink

// 链路和邻居消息都使用按 4 字节对齐的 rtattr. 属性长度包含头部, 填充只参与步进.
func networkDeviceAttr(data []byte, kind uint16) []byte {
	for len(data) >= unix.SizeofRtAttr {
		n := int(binary.NativeEndian.Uint16(data))
		step := (n + 3) &^ 3
		if n < unix.SizeofRtAttr || step > len(data) {
			return nil
		}
		if binary.NativeEndian.Uint16(data[2:]) == kind {
			return data[unix.SizeofRtAttr:n]
		}
		data = data[step:]
	}
	return nil
}

func (links networkDeviceLinks) link(msg syscall.NetlinkMessage, emit func(DeviceEvent)) {
	var info unix.IfInfomsg
	n, err := binary.Decode(msg.Data, binary.NativeEndian, &info)
	if err != nil || info.Type != unix.ARPHRD_ETHER || info.Flags&unix.IFF_LOOPBACK != 0 {
		return
	}
	if info.Family != unix.AF_UNSPEC && info.Family != unix.AF_BRIDGE {
		return
	}
	prev := links[info.Index]
	if info.Family == unix.AF_BRIDGE || msg.Header.Type == unix.RTM_DELLINK {
		// 网桥移除成员时也会发送 DELLINK, 对应网口仍可独立使用.
		if info.Family == unix.AF_UNSPEC {
			delete(links, info.Index)
		}
		if prev.name != "" {
			emit(DeviceEvent{Kind: DeviceRefresh, Interface: prev.name})
		}
		return
	}
	link := networkDeviceLink{
		name: unix.ByteSliceToString(networkDeviceAttr(msg.Data[n:], unix.IFLA_IFNAME)),
		up:   info.Flags&unix.IFF_UP != 0, running: info.Flags&unix.IFF_RUNNING != 0,
	}
	if master := networkDeviceAttr(msg.Data[n:], unix.IFLA_MASTER); len(master) == 4 {
		link.master = binary.NativeEndian.Uint32(master)
	}
	if link.name != "" && link != prev {
		links[info.Index] = link
		emit(DeviceEvent{Kind: DeviceRefresh, Interface: link.name})
	}
}

func (links networkDeviceLinks) neighbor(msg syscall.NetlinkMessage, emit func(DeviceEvent)) {
	var nd unix.NdMsg
	n, err := binary.Decode(msg.Data, binary.NativeEndian, &nd)
	if err != nil || nd.Flags&unix.NTF_PROXY != 0 || nd.State&(unix.NUD_PERMANENT|unix.NUD_NOARP) != 0 {
		return
	}
	event := DeviceEvent{Interface: links[nd.Ifindex].name}
	mac := networkDeviceAttr(msg.Data[n:], unix.NDA_LLADDR)
	if event.Interface == "" || len(mac) != 6 {
		return
	}
	event.MAC = DeviceMAC(net.HardwareAddr(mac).String())
	if event.MAC == "" {
		return
	}
	// 动态 FDB 按 MAC 的学习和删除报告. IP 邻居按可达性报告, 由上层汇总同一 MAC 的多条证据.
	switch nd.Family {
	case unix.AF_BRIDGE:
		event.Kind = DeviceBridgeJoin
		if msg.Header.Type == unix.RTM_DELNEIGH {
			event.Kind = DeviceBridgeLeave
		}
	case unix.AF_INET, unix.AF_INET6:
		if addr, ok := netip.AddrFromSlice(networkDeviceAttr(msg.Data[n:], unix.NDA_DST)); ok {
			event.Address = addr.Unmap().String()
		}
		event.Kind = DeviceUnreachable
		if msg.Header.Type == unix.RTM_NEWNEIGH && nd.State == unix.NUD_REACHABLE {
			event.Kind = DeviceReachable
		}
	default:
		return
	}
	emit(event)
}
