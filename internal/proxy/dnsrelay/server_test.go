package dnsrelay

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func relayPackets(t *testing.T, edns, parts int) ([]byte, []byte) {
	t.Helper()
	name := dnsmessage.MustNewName("relay.example.")
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 123, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}},
	}
	if edns > 0 {
		msg.Additionals = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("."), Class: dnsmessage.Class(edns)},
			Body:   &dnsmessage.OPTResource{},
		}}
	}
	query, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	var txt []string
	for range parts {
		txt = append(txt, strings.Repeat("a", 200))
	}
	msg.Answers = []dnsmessage.Resource{{
		Header: dnsmessage.ResourceHeader{Name: name, Class: dnsmessage.ClassINET},
		Body:   &dnsmessage.TXTResource{TXT: txt},
	}}
	msg.Response, msg.RecursionAvailable = true, true
	reply, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return query, reply
}

func TestUDPReplySize(t *testing.T) {
	for _, tc := range []struct {
		edns, parts int
		truncated   bool
	}{
		{0, 1, false}, {0, 3, true}, {600, 3, true}, {1232, 3, false}, {4096, 7, true},
	} {
		query, reply := relayPackets(t, tc.edns, tc.parts)
		packet := udpReply(query, reply)
		var got dnsmessage.Message
		if got.Unpack(packet) != nil || got.Truncated != tc.truncated || !got.Response || got.ID != 123 ||
			len(got.Questions) != 1 || got.Questions[0].Name.String() != "relay.example." ||
			(tc.truncated && (len(packet) > 512 || len(got.Answers) != 0)) || (!tc.truncated && !bytes.Equal(reply, packet)) {
			t.Errorf("EDNS %d, parts %d: %d bytes, %+v", tc.edns, tc.parts, len(packet), got.Header)
		}
	}
}

func startTestRelay(t *testing.T, resolve func(context.Context, netip.Addr, []byte) []byte) string {
	t.Helper()
	server, err := listenRelay("[::]:0")
	if err != nil {
		t.Fatal(err)
	}
	server.resolve = func(ctx context.Context, from netip.Addr, request []byte) []byte {
		if !from.IsLoopback() {
			return nil
		}
		if _, ok := ctx.Deadline(); !ok || from.Is4In6() || from.Zone() != "" {
			t.Errorf("unexpected deadline or address: %v %v", ok, from)
		}
		return resolve(ctx, from, request)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- server.run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("relay blocked on shutdown")
		}
	})
	return strconv.Itoa(server.tcp.Addr().(*net.TCPAddr).Port)
}

func dialRelay(t *testing.T, network, host, port string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout(network, net.JoinHostPort(host, port), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	return conn
}

func TestRelayDualStack(t *testing.T) {
	query, reply := relayPackets(t, 0, 3)
	for _, host := range []string{"127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			if host == "::1" {
				l, err := net.Listen("tcp6", "[::1]:0")
				if err != nil {
					t.Skip("requires IPv6 loopback")
				}
				l.Close()
			}
			port := startTestRelay(t, func(ctx context.Context, addr netip.Addr, data []byte) []byte {
				if addr.String() != host || !bytes.Equal(query, data) {
					t.Error("unexpected DNS request", addr, data)
				}
				return reply
			})
			udp := dialRelay(t, "udp", host, port)
			if _, err := udp.Write(query); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, 2048)
			n, err := udp.Read(buf)
			var truncated dnsmessage.Message
			if err != nil || truncated.Unpack(buf[:n]) != nil || !truncated.Truncated {
				t.Fatal("expected truncated response", err)
			}
			// 同一客户端改用 TCP 重试, 复用连接并验证多条请求的长度边界.
			tcp := dialRelay(t, "tcp", host, port)
			frame := binary.BigEndian.AppendUint16(nil, uint16(len(query)))
			frame = append(frame, query...)
			if _, err := tcp.Write(bytes.Repeat(frame, 2)); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err := io.ReadFull(tcp, buf[:2+len(reply)]); err != nil ||
					int(binary.BigEndian.Uint16(buf)) != len(reply) || !bytes.Equal(reply, buf[2:2+len(reply)]) {
					t.Fatal("unexpected TCP reply", err)
				}
			}
		})
	}
}

func TestRelayCapacityAndCancellation(t *testing.T) {
	query, _ := relayPackets(t, 0, 1)
	called := make(chan struct{}, udpWorkers+1)
	port := startTestRelay(t, func(ctx context.Context, addr netip.Addr, data []byte) []byte {
		called <- struct{}{}
		<-ctx.Done()
		return nil
	})
	udp := dialRelay(t, "udp", "127.0.0.1", port)
	for range udpWorkers {
		if _, err := udp.Write(query); err != nil {
			t.Fatal(err)
		}
		select {
		case <-called:
		case <-time.After(time.Second):
			t.Fatal("missing request")
		}
	}
	if _, err := udp.Write(query); err != nil {
		t.Fatal(err)
	}
	select {
	case <-called:
		t.Fatal("UDP request limit exceeded")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestRelayListenFailure(t *testing.T) {
	taken, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	addr := taken.LocalAddr().String()
	if err := Serve(t.Context(), addr, nil); err == nil {
		t.Fatal("expected UDP bind failure")
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal("leaked TCP listener", err)
	}
	l.Close()
}
