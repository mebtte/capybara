package openwrt

import (
	"context"
	"net"
	"testing"
	"time"

	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

func TestDoHMetrics(t *testing.T) {
	for _, code := range []dnsmessage.RCode{dnsmessage.RCodeNotImplemented, dnsmessage.RCodeSuccess} {
		socket, client := net.Pipe()
		t.Cleanup(func() { socket.Close(); client.Close() })
		done := make(chan struct{})
		results := []doh.Result{{LatencyMs: 12}, {Reason: "timeout"}, {LatencyMs: 18}}
		go func() {
			defer close(done)
			readDoHMetrics(client, []doh.Provider{{}, {Target: "s0123456789abcdef"}, {}}, results)
		}()
		buf := make([]byte, 512)
		socket.SetDeadline(time.Now().Add(time.Second))
		n, err := socket.Read(buf)
		var msg dnsmessage.Message
		if err != nil || msg.Unpack(buf[:n]) != nil || len(msg.Questions) != 1 || msg.RecursionDesired {
			t.Fatal(err)
		}
		q := msg.Questions[0]
		if q.Name.String() != "servers.bind." || q.Class != dnsmessage.ClassCHAOS || q.Type != dnsmessage.TypeTXT {
			t.Fatal(q)
		}
		msg.Response, msg.RCode = true, code
		if code == dnsmessage.RCodeSuccess {
			msg.Answers = []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type},
				Body:   &dnsmessage.TXTResource{TXT: []string{"127.0.0.1#19554 92 3", "127.0.1.2#19053 0 0", "127.0.0.1#19553 101 3", "192.168.1.1#19555 20 1", "127.0.0.1#19555 0 -1"}},
			}}
		}
		answer, err := msg.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := socket.Write(answer); err != nil {
			t.Fatal(err)
		}
		<-done
		if results[0].LatencyMs != 12 || results[1].Reason != "timeout" || results[2].Queries != nil || results[2].Errors != nil {
			t.Fatal(results)
		}
		if code == dnsmessage.RCodeSuccess {
			if results[0].Queries == nil || *results[0].Queries != 101 || results[0].Errors == nil || *results[0].Errors != 3 || results[1].Queries == nil || *results[1].Queries != 0 {
				t.Fatal(results)
			}
		} else if results[0].Queries != nil || results[1].Queries != nil {
			t.Fatal(results)
		}
	}
}

func TestDoHMetricsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	items := []doh.Result{{LatencyMs: 8}}
	New().dohMetrics(ctx, []doh.Provider{{}}, items)
	if items[0].Queries != nil || items[0].LatencyMs != 8 {
		t.Fatal(items)
	}
}
