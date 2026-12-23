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
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const TestDomain = "example.com"
const mimeDNS = "application/dns-message"

// DirectDialer 供连接测试和独立转发器使用. 仅通过指定的引导 DNS 解析服务商,
// 连接已核对的公网 IP, TLS 仍按服务商原域名校验证书.
func DirectDialer(servers []string) func(context.Context, string, string) (net.Conn, error) {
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
		var op *net.OpError
		var timeout net.Error
		switch {
		case errors.Is(err, ErrProxy), errors.As(err, &op) && op.Op == "proxyconnect":
			return Result{Reason: "proxy"}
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

// 每个服务商独立建立连接. 直连使用引导 DNS, CONNECT 将原域名交给指定出口解析.
func probeClient(p Provider, endpoint *url.URL) *http.Client {
	tr := &http.Transport{ForceAttemptHTTP2: true, DisableCompression: true, MaxResponseHeaderBytes: 16384}
	if p.Target == "" {
		tr.DialContext = DirectDialer(p.Bootstrap)
	} else {
		// 仅接受服务端生成的本机认证入口. 出口缺失时该项立即失败.
		if endpoint == nil || endpoint.Scheme != "http" || endpoint.Port() == "" || endpoint.User.Username() == "" {
			return nil
		}
		addr, err := netip.ParseAddr(endpoint.Hostname())
		password, _ := endpoint.User.Password()
		if err != nil || !addr.IsLoopback() || password == "" {
			return nil
		}
		tr.Proxy = http.ProxyURL(endpoint)
		tr.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
			if resp.StatusCode != http.StatusOK {
				return ErrProxy
			}
			return nil
		}
	}
	return &http.Client{
		Timeout: 7 * time.Second, Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Test 独立测试直连服务商. 需要代理的服务商报告出口不可用.
func Test(ctx context.Context, req TestRequest) ([]Result, error) {
	return TestWithProxies(ctx, req, nil)
}

// TestWithProxies 按订阅或分组 ID 选取本机 HTTP 代理, 每项独立报告结果.
func TestWithProxies(ctx context.Context, req TestRequest, proxies map[string]*url.URL) ([]Result, error) {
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
			client := probeClient(p, proxies[p.Target])
			if client == nil {
				results[i] = Result{Reason: "proxy"}
				return
			}
			defer client.CloseIdleConnections()
			results[i] = probe(ctx, p, req.Domain, client)
		})
	}
	group.Wait()
	return results, nil
}
