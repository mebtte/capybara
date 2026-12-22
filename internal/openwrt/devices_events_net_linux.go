package openwrt

import (
	"context"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func watchNetworkDevices(ctx context.Context, emit func(DeviceEvent)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	socket := os.NewFile(uintptr(fd), "device-netlink")
	defer socket.Close()
	addr := &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: unix.RTMGRP_LINK | unix.RTMGRP_NEIGH}
	if err := unix.Bind(fd, addr); err != nil {
		return err
	}
	conn, err := socket.SyscallConn()
	if err != nil {
		return err
	}

	// 先订阅再初始化索引. 后续由链路通知维护映射, 邻居变化只查内存.
	interfaces, err := net.Interfaces()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	links := networkDeviceLinks{}
	for _, iface := range interfaces {
		if len(iface.HardwareAddr) == 6 && iface.Flags&net.FlagLoopback == 0 {
			links[int32(iface.Index)] = networkDeviceLink{
				name: iface.Name, up: iface.Flags&net.FlagUp != 0, running: iface.Flags&net.FlagRunning != 0,
			}
		}
	}

	// 交给 Go 的网络轮询器等待消息. 关闭文件会立即唤醒阻塞的 Read.
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	defer stop()
	emit(DeviceEvent{Kind: DeviceEventsReady})
	buf := make([]byte, 64*1024)
	for ctx.Err() == nil {
		if err := links.receive(conn, buf, emit); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
	return ctx.Err()
}

func (links networkDeviceLinks) receive(conn syscall.RawConn, buf []byte, emit func(DeviceEvent)) error {
	var n, flags int
	var from unix.Sockaddr
	var recvErr error
	err := conn.Read(func(fd uintptr) bool {
		n, _, flags, from, recvErr = unix.Recvmsg(int(fd), buf, nil, 0)
		return recvErr != unix.EAGAIN
	})
	if err != nil {
		return err
	}
	if recvErr == unix.EINTR {
		return nil
	}
	if recvErr != nil {
		return recvErr
	}
	return links.packet(from, flags, buf[:n], emit)
}

func (links networkDeviceLinks) packet(from unix.Sockaddr, flags int, buf []byte, emit func(DeviceEvent)) error {
	// 以 recvmsg 返回的发送方地址验证内核来源. 丢包或截断后交给上层重连并核对快照.
	if sender, ok := from.(*unix.SockaddrNetlink); !ok || sender.Pid != 0 {
		return nil
	}
	if flags&unix.MSG_TRUNC != 0 {
		return unix.ENOBUFS
	}
	msgs, err := syscall.ParseNetlinkMessage(buf)
	if err != nil {
		return err
	}
	for _, msg := range msgs {
		switch msg.Header.Type {
		case unix.NLMSG_OVERRUN:
			return unix.ENOBUFS
		case unix.NLMSG_ERROR:
			return unix.EIO
		case unix.RTM_NEWLINK, unix.RTM_DELLINK:
			links.link(msg, emit)
		case unix.RTM_NEWNEIGH, unix.RTM_DELNEIGH:
			links.neighbor(msg, emit)
		}
	}
	return nil
}
