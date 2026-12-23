package dnsrelay

import (
	"bytes"
	"context"
	"crypto/rand"
	"net"
	"net/netip"
	"slices"
	"time"
)

// 只接受 netifd 提供的 IP, 排除回环和路由器自身的全部地址.
// 上行路由器常使用私网地址, 链路本地 IPv6 地址则必须指定接口.
func wanServers(raw []string, local map[netip.Addr]bool) []string {
	var servers []string
	for _, value := range raw {
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.Is4In6() || ip.IsLoopback() || local[ip.WithZone("")] {
			continue
		}
		if ip.Is6() && ip.IsLinkLocalUnicast() {
			if ip.Zone() == "" {
				continue
			}
		} else if !ip.IsGlobalUnicast() || ip.Zone() != "" || (ip.Is4() && ip.As4()[0] == 0) {
			continue
		}
		addr := net.JoinHostPort(ip.String(), "53")
		if !slices.Contains(servers, addr) {
			servers = append(servers, addr)
		}
	}
	return servers
}

func currentWAN(raw []string) []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	local := map[netip.Addr]bool{}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok {
			if ip, valid := netip.AddrFromSlice(network.IP); valid {
				local[ip.Unmap()] = true
			}
		}
	}
	return wanServers(raw, local)
}

// WAN 查询直接连接上游 53 端口, 每次换用随机 ID. 收到截断响应后向同一家重试 TCP.
func queryWAN(ctx context.Context, servers []string, packet []byte) []byte {
	if len(packet) < 12 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 1400*time.Millisecond)
	defer cancel()
	end, _ := ctx.Deadline()
	request := bytes.Clone(packet)
	for i, server := range servers {
		rand.Read(request[:2])
		h, q, ok := question(request)
		if !ok || ctx.Err() != nil {
			return nil
		}
		attempt, stop := context.WithTimeout(ctx, time.Until(end)/time.Duration(len(servers)-i))
		reply := plainQuery(attempt, "udp", server, request)
		if header, valid := validReply(reply, h, q); valid && header.Truncated {
			reply = plainQuery(attempt, "tcp", server, request)
		}
		stop()
		if nodeAnswer(reply, h, q) {
			copy(reply[:2], packet[:2])
			return reply
		}
	}
	return nil
}
