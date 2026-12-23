package runtime

import (
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"time"
)

func (s *Service) serveProxy() {
	defer close(s.done)
	slots := make(chan struct{}, 64)
	for {
		c, err := s.socket.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				s.handle(c)
			}()
		default:
			c.Close()
		}
	}
}

func (s *Service) handle(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(200 * time.Millisecond))
	var name [255]byte
	if _, err := io.ReadFull(c, name[:1]); err != nil {
		return
	}
	explain := name[0] == 0
	var peer netip.Addr
	local := false
	if explain {
		if _, err := io.ReadFull(c, name[:1]); err != nil {
			return
		}
	}
	if name[0] == 0 {
		if _, err := io.ReadFull(c, name[:1]); err != nil {
			return
		}
		op := name[0]
		if op == statsQuery {
			s.writeStats(c)
			return
		}
		if op != peerQuery && op != peerLocal {
			return
		}
		var raw [16]byte
		if _, err := io.ReadFull(c, raw[:]); err != nil {
			return
		}
		peer = netip.AddrFrom16(raw).Unmap()
		explain, local = false, op == peerLocal
		if _, err := io.ReadFull(c, name[:1]); err != nil || name[0] == 0 {
			return
		}
	}
	n := int(name[0])
	if _, err := io.ReadFull(c, name[:n]); err != nil {
		return
	}
	if peer.IsValid() {
		if _, err := c.Write([]byte{accepted}); err != nil {
			return
		}
	}
	r, source := s.match(string(name[:n]), peer, local, explain)
	if explain {
		r.Remark = ""
		json.NewEncoder(c).Encode(result{r, source})
		return
	}
	if r.Action != "block" && r.Action != "map" {
		io.WriteString(c, "{}")
		return
	}
	json.NewEncoder(c).Encode(struct{ Action, IPv4, IPv6 string }{r.Action, r.IPv4, r.IPv6})
}
