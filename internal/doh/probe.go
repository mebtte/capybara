package doh

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const TestDomain = "example.com"
const mimeDNS = "application/dns-message"

// 在用户指定的引导 DNS 上解析服务主机, 并直接连接已核对的 IP. TLS 仍按原域名校验证书.
func dialResolver(servers []string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		dialer := net.Dialer{Timeout: 2 * time.Second}
		if _, err := netip.ParseAddr(host); err != nil {
			host += "."
		}
		last := errBootstrap
		for _, server := range servers {
			resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, net.JoinHostPort(server, "53"))
			}}
			attempt, cancel := context.WithTimeout(ctx, 2*time.Second)
			ips, err := resolver.LookupNetIP(attempt, "ip", host)
			cancel()
			if err != nil {
				continue
			}
			for _, ip := range ips {
				ip = ip.Unmap()
				if !public(ip) {
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				last = err
			}
			if ctx.Err() != nil {
				break
			}
		}
		return nil, last
	}
}

var errBootstrap = errors.New("doh: bootstrap failed")

func probe(ctx context.Context, p Provider, domain string, client *http.Client) Result {
	start := time.Now()
	name, err := dnsmessage.NewName(strings.TrimSuffix(domain, ".") + ".")
	if err != nil {
		return Result{Reason: "dns"}
	}
	question := dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	query := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true}, Questions: []dnsmessage.Question{question}}
	raw, err := query.Pack()
	if err != nil {
		return Result{Reason: "dns"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(raw))
	if err != nil {
		return Result{Reason: "http"}
	}
	req.Header.Set("Content-Type", mimeDNS)
	req.Header.Set("Accept", mimeDNS)
	resp, err := client.Do(req)
	if err != nil {
		var verify *tls.CertificateVerificationError
		var timeout net.Error
		switch {
		case errors.Is(err, errBootstrap):
			return Result{Reason: "bootstrap"}
		case errors.As(err, &verify):
			return Result{Reason: "tls"}
		case errors.As(err, &timeout) && timeout.Timeout():
			return Result{Reason: "timeout"}
		default:
			return Result{Reason: "network"}
		}
	}
	defer resp.Body.Close()
	content, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || content != mimeDNS {
		return Result{Reason: "http"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	var msg dnsmessage.Message
	if err != nil || len(body) > 65535 || msg.Unpack(body) != nil || !msg.Response || msg.Truncated || msg.ID != query.ID ||
		len(msg.Questions) != 1 || msg.Questions[0].Type != question.Type || msg.Questions[0].Class != question.Class ||
		!strings.EqualFold(msg.Questions[0].Name.String(), name.String()) ||
		(msg.RCode != dnsmessage.RCodeSuccess && msg.RCode != dnsmessage.RCodeNameError) {
		return Result{Reason: "dns"}
	}
	// NXDOMAIN 也是有效的 DNS 响应. 查询用户输入的名称时, 空记录与传输错误分开展示.
	result := Result{LatencyMs: max(1, int(time.Since(start).Milliseconds()))}
	for _, answer := range msg.Answers {
		if a, ok := answer.Body.(*dnsmessage.AResource); ok {
			result.Addresses = append(result.Addresses, netip.AddrFrom4(a.A).String())
		}
	}
	return result
}

// Test 直接向候选服务发起 RFC 8484 查询, 不触碰路由器现有的 DNS 配置.
func Test(ctx context.Context, req TestRequest) ([]Result, error) {
	if !req.Valid() {
		return nil, ErrInvalid
	}
	if req.Domain == "" {
		req.Domain = TestDomain
	}
	results := make([]Result, len(req.Providers))
	var group sync.WaitGroup
	for i, p := range req.Providers {
		group.Go(func() {
			tr := &http.Transport{DialContext: dialResolver(p.Bootstrap), ForceAttemptHTTP2: true, DisableCompression: true, MaxResponseHeaderBytes: 16384}
			defer tr.CloseIdleConnections()
			client := &http.Client{Timeout: 7 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			results[i] = probe(ctx, p, req.Domain, client)
		})
	}
	group.Wait()
	return results, nil
}
