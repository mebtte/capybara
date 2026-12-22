package openwrt

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// 仅订阅本机消息, 在空闲网络也应能立即取消并重新订阅.
func TestNetworkDeviceSubscription(t *testing.T) {
	for range 2 {
		ctx, cancel := context.WithCancel(t.Context())
		ready := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- watchNetworkDevices(ctx, func(e DeviceEvent) {
				if e.Kind == DeviceEventsReady {
					close(ready)
				}
			})
		}()
		select {
		case <-ready:
			time.Sleep(10 * time.Millisecond)
		case err := <-done:
			cancel()
			t.Fatalf("subscribe: %v", err)
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("subscribe timed out")
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("listener did not exit")
		}
	}
}

func networkTestPacket(typ uint16, data any, attrs ...[]byte) []byte {
	packet, err := binary.Append(make([]byte, unix.NLMSG_HDRLEN), binary.NativeEndian, data)
	if err != nil {
		panic(err)
	}
	for _, attr := range attrs {
		packet = append(packet, attr...)
	}
	binary.NativeEndian.PutUint32(packet, uint32(len(packet)))
	binary.NativeEndian.PutUint16(packet[4:], typ)
	return packet
}

func networkTestAttr(kind uint16, data []byte) []byte {
	n := len(data) + unix.SizeofRtAttr
	attr := make([]byte, (n+3)&^3)
	binary.NativeEndian.PutUint16(attr, uint16(n))
	binary.NativeEndian.PutUint16(attr[2:], kind)
	copy(attr[unix.SizeofRtAttr:], data)
	return attr
}

func TestNetworkDeviceNeighbors(t *testing.T) {
	links := networkDeviceLinks{4: {name: "lan1"}, 5: {name: "br-lan"}}
	const mac = "02:00:00:00:00:ab"
	ll := networkTestAttr(unix.NDA_LLADDR, []byte{2, 0, 0, 0, 0, 0xab})
	var batch []byte
	for _, tc := range []struct {
		typ uint16
		nd  unix.NdMsg
		ip  string
	}{
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_BRIDGE, Ifindex: 4, State: unix.NUD_REACHABLE, Flags: unix.NTF_OFFLOADED}, ""},
		{unix.RTM_DELNEIGH, unix.NdMsg{Family: unix.AF_BRIDGE, Ifindex: 4, State: unix.NUD_STALE}, ""},
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_INET, Ifindex: 5, State: unix.NUD_REACHABLE}, "192.168.1.7"},
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_INET6, Ifindex: 5, State: unix.NUD_REACHABLE}, "fd00:0:0::c"},
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_INET6, Ifindex: 5, State: unix.NUD_STALE}, "fd00::c"},
		{unix.RTM_DELNEIGH, unix.NdMsg{Family: unix.AF_INET, Ifindex: 5, State: unix.NUD_REACHABLE}, "192.168.1.7"},
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_INET, Ifindex: 5, State: unix.NUD_FAILED}, "192.168.1.7"},
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_BRIDGE, Ifindex: 4, State: unix.NUD_PERMANENT}, ""},
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_BRIDGE, Ifindex: 4, State: unix.NUD_NOARP}, ""},
		{unix.RTM_NEWNEIGH, unix.NdMsg{Family: unix.AF_INET, Ifindex: 5, State: unix.NUD_REACHABLE, Flags: unix.NTF_PROXY}, "192.168.1.7"},
	} {
		var dst []byte
		if tc.ip != "" {
			dst = networkTestAttr(unix.NDA_DST, netip.MustParseAddr(tc.ip).AsSlice())
		}
		batch = append(batch, networkTestPacket(tc.typ, tc.nd, ll, dst)...)
	}
	var got []DeviceEvent
	emit := func(e DeviceEvent) { got = append(got, e) }
	if err := links.packet(&unix.SockaddrNetlink{}, 0, batch, emit); err != nil {
		t.Fatal(err)
	}
	want := []DeviceEvent{
		{Kind: DeviceBridgeJoin, MAC: mac, Interface: "lan1"},
		{Kind: DeviceBridgeLeave, MAC: mac, Interface: "lan1"},
		{Kind: DeviceReachable, MAC: mac, Interface: "br-lan", Address: "192.168.1.7"},
		{Kind: DeviceReachable, MAC: mac, Interface: "br-lan", Address: "fd00::c"},
		{Kind: DeviceUnreachable, MAC: mac, Interface: "br-lan", Address: "fd00::c"},
		{Kind: DeviceUnreachable, MAC: mac, Interface: "br-lan", Address: "192.168.1.7"},
		{Kind: DeviceUnreachable, MAC: mac, Interface: "br-lan", Address: "192.168.1.7"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestNetworkDeviceLink(t *testing.T) {
	links := networkDeviceLinks{}
	var got []string
	emit := func(e DeviceEvent) {
		if e.Kind != DeviceRefresh {
			t.Fatal(e)
		}
		got = append(got, e.Interface)
	}
	info := unix.IfInfomsg{Index: 7, Type: unix.ARPHRD_ETHER, Flags: unix.IFF_UP | unix.IFF_RUNNING}
	send := func(typ uint16, name string) {
		packet := networkTestPacket(typ, info, networkTestAttr(unix.IFLA_IFNAME, []byte(name+"\x00")))
		if err := links.packet(&unix.SockaddrNetlink{}, 0, packet, emit); err != nil {
			t.Fatal(err)
		}
	}
	send(unix.RTM_NEWLINK, "lan1")
	send(unix.RTM_NEWLINK, "lan1")
	info.Flags = unix.IFF_UP
	send(unix.RTM_NEWLINK, "lan1")
	send(unix.RTM_NEWLINK, "lan2")
	info.Family = unix.AF_BRIDGE
	send(unix.RTM_DELLINK, "lan2")
	if links[7].name != "lan2" {
		t.Fatal(links)
	}
	info.Family = unix.AF_UNSPEC
	send(unix.RTM_DELLINK, "lan2")
	if len(links) != 0 || !slices.Equal(got, []string{"lan1", "lan1", "lan2", "lan2", "lan2"}) {
		t.Fatal(links, got)
	}
}

func TestNetworkDevicePacket(t *testing.T) {
	links := networkDeviceLinks{4: {name: "lan1"}}
	emit := func(e DeviceEvent) { t.Fatal(e) }
	kernel := &unix.SockaddrNetlink{}
	overrun := networkTestPacket(unix.NLMSG_OVERRUN, []byte{})
	if err := links.packet(&unix.SockaddrNetlink{Pid: 123}, 0, overrun, emit); err != nil {
		t.Fatal(err)
	}
	if err := links.packet(kernel, unix.MSG_TRUNC, nil, emit); !errors.Is(err, unix.ENOBUFS) {
		t.Fatal(err)
	}
	if err := links.packet(kernel, 0, overrun, emit); !errors.Is(err, unix.ENOBUFS) {
		t.Fatal(err)
	}
	nd := unix.NdMsg{Family: unix.AF_BRIDGE, Ifindex: 4, State: unix.NUD_REACHABLE}
	for _, attr := range [][]byte{
		nil, {0, 0, 0, 0}, {255, 255, 0, 0},
		networkTestAttr(unix.NDA_LLADDR, []byte{1, 0, 0, 0, 0, 1}),
		networkTestAttr(unix.NDA_LLADDR, []byte{0, 0, 0, 0, 0, 0}),
	} {
		if err := links.packet(kernel, 0, networkTestPacket(unix.RTM_NEWNEIGH, nd, attr), emit); err != nil {
			t.Fatal(err)
		}
	}
}
