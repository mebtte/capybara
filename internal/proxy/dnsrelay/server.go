package dnsrelay

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

const (
	relayTimeout = 8 * time.Second
	udpWorkers   = 64
	tcpClients   = 16
)

type relayServer struct {
	tcp       *net.TCPListener
	udp       *net.UDPConn
	resolve   func(context.Context, netip.Addr, []byte) []byte
	providers *dohRuntime
	nodes     *nodeRuntime
	jobs      sync.WaitGroup
}

// Serve 同时监听 TCP 和 UDP. 防火墙只将已配置设备的查询转到这里.
// resolve 接收原始 DNS 报文, 并在上下文取消时结束上游请求.
func Serve(ctx context.Context, addr string, resolve func(context.Context, netip.Addr, []byte) []byte) error {
	return serve(ctx, addr, resolve, nil)
}

func serve(ctx context.Context, addr string, resolve func(context.Context, netip.Addr, []byte) []byte, providers *dohRuntime) error {
	if ctx.Err() != nil {
		return nil
	}
	s, err := listenRelay(addr)
	if err != nil {
		return err
	}
	s.resolve, s.providers = resolve, providers
	if providers != nil {
		s.nodes = &nodeRuntime{dir: providers.dir}
		if err := s.nodes.ready(); err != nil {
			s.tcp.Close()
			s.udp.Close()
			return err
		}
		defer s.nodes.close()
		stopStats := providers.serveStats()
		defer stopStats()
	}
	return s.run(ctx)
}

func listenRelay(addr string) (*relayServer, error) {
	a, err := net.ResolveTCPAddr("tcp", addr)
	if err != nil {
		return nil, err
	}
	tcp, err := net.ListenTCP("tcp", a)
	if err != nil {
		return nil, err
	}
	udp, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(tcp.Addr().(*net.TCPAddr).AddrPort()))
	if err != nil {
		tcp.Close()
		return nil, err
	}
	return &relayServer{tcp: tcp, udp: udp}, nil
}

func (s *relayServer) run(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	errs := make(chan error, 2)
	s.jobs.Go(func() { errs <- s.serveUDP(ctx) })
	s.jobs.Go(func() { errs <- s.serveTCP(ctx) })
	var err error
	select {
	case <-ctx.Done():
	case err = <-errs:
	}
	// 任一协议监听失败时一起释放端口, 由 procd 重启完整服务.
	cancel()
	s.tcp.Close()
	s.udp.Close()
	s.jobs.Wait()
	return err
}

func (s *relayServer) answer(ctx context.Context, peer, dst netip.Addr, query []byte) []byte {
	ctx, cancel := context.WithTimeout(ctx, relayTimeout)
	defer cancel()
	peer = peer.Unmap().WithZone("")
	if peer.IsLoopback() && dst.Unmap() == nodeAddress && s.nodes != nil {
		return s.nodes.query(ctx, query)
	}
	if i := providerIndex(peer, dst.Unmap()); i >= 0 && s.providers != nil {
		return s.providers.query(ctx, peer, i, query)
	}
	return s.resolve(ctx, peer, query)
}

func (s *relayServer) serveUDP(ctx context.Context) error {
	// 复用一个接收缓冲区, 仅按每次的报文长度为有空位的请求分配内存.
	buf := make([]byte, 65535)
	var control []byte
	if ipv4.NewPacketConn(s.udp).SetControlMessage(ipv4.FlagDst, true) == nil {
		control = ipv4.NewControlMessage(ipv4.FlagDst)
	}
	if ipv6.NewPacketConn(s.udp).SetControlMessage(ipv6.FlagDst, true) == nil {
		control = append(control, ipv6.NewControlMessage(ipv6.FlagDst)...)
	}
	slots := make(chan struct{}, udpWorkers)
	for {
		n, cn, _, peer, err := s.udp.ReadMsgUDPAddrPort(buf, control)
		if err != nil {
			return err
		}
		if n < 12 {
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			continue
		}
		query := bytes.Clone(buf[:n])
		src, dst := udpSource(peer.Addr(), control[:cn])
		s.jobs.Go(func() {
			defer func() { <-slots }()
			reply := s.answer(ctx, peer.Addr(), dst, query)
			if packet := udpReply(query, reply); len(packet) > 0 {
				s.udp.WriteMsgUDPAddrPort(packet, src, peer)
			}
		})
	}
}

// 同一网桥可能有多个地址. 用重定向后的目的地址回包, 让连接跟踪匹配原 DNS 查询.
func udpSource(peer netip.Addr, control []byte) ([]byte, netip.Addr) {
	if peer.Unmap().Is4() {
		var cm ipv4.ControlMessage
		if cm.Parse(control) == nil && cm.Dst != nil {
			dst, _ := netip.AddrFromSlice(cm.Dst)
			return (&ipv4.ControlMessage{Src: cm.Dst}).Marshal(), dst
		}
	} else {
		var cm ipv6.ControlMessage
		if cm.Parse(control) == nil && cm.Dst != nil {
			dst, _ := netip.AddrFromSlice(cm.Dst)
			return (&ipv6.ControlMessage{Src: cm.Dst, IfIndex: cm.IfIndex}).Marshal(), dst
		}
	}
	return nil, netip.Addr{}
}

// 按 EDNS 声明的容量和 IPv6 最小 MTU 限制回复. 过长时保留完整问题并置 TC,
// 让客户端通过 TCP 重试, 避免直接裁切导致记录或压缩指针残缺.
func udpReply(query, reply []byte) []byte {
	if len(reply) <= 512 {
		return reply
	}
	var p dnsmessage.Parser
	if _, err := p.Start(query); err != nil {
		return nil
	}
	q, err := p.Question()
	if err != nil || p.SkipAllQuestions() != nil || p.SkipAllAnswers() != nil || p.SkipAllAuthorities() != nil {
		return nil
	}
	for {
		h, err := p.AdditionalHeader()
		if err != nil {
			break
		}
		if h.Type == dnsmessage.TypeOPT {
			if len(reply) <= min(int(h.Class), 1232) {
				return reply
			}
			break
		}
		if p.SkipAdditional() != nil {
			break
		}
	}
	h, err := p.Start(reply)
	if err != nil {
		return nil
	}
	h.Truncated = true
	m := dnsmessage.Message{Header: h, Questions: []dnsmessage.Question{q}}
	packet, _ := m.Pack()
	return packet
}

func (s *relayServer) serveTCP(ctx context.Context) error {
	// 为 TCP 重试单独预留容量, 让 UDP 请求高峰期间仍能取回完整答案.
	slots := make(chan struct{}, tcpClients)
	for {
		conn, err := s.tcp.AcceptTCP()
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			s.jobs.Go(func() {
				defer func() { <-slots }()
				s.stream(ctx, conn)
			})
		default:
			conn.Close()
		}
	}
}

func (s *relayServer) stream(ctx context.Context, conn *net.TCPConn) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	peer := conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr()
	dst := conn.LocalAddr().(*net.TCPAddr).AddrPort().Addr()
	var size [2]byte
	for {
		conn.SetReadDeadline(time.Now().Add(relayTimeout))
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint16(size[:])
		if n < 12 {
			return
		}
		query := make([]byte, n)
		if _, err := io.ReadFull(conn, query); err != nil {
			return
		}
		reply := s.answer(ctx, peer, dst, query)
		if len(reply) == 0 || len(reply) > 65535 {
			return
		}
		binary.BigEndian.PutUint16(size[:], uint16(len(reply)))
		frame := net.Buffers{size[:], reply}
		conn.SetWriteDeadline(time.Now().Add(relayTimeout))
		if _, err := frame.WriteTo(conn); err != nil {
			return
		}
	}
}
