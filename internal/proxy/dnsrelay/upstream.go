package dnsrelay

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// 通过回环连接固定的 Mihomo 隧道. HTTPS 仍校验实际服务商的证书, 引导过程只用 IP.
type upstream struct{ url, tunnel string }

var providers = []upstream{
	{"https://cloudflare-dns.com/dns-query", "127.0.0.1:19054"},
	{"https://dns.google/dns-query", "127.0.0.1:19055"},
}

func (u upstream) query(ctx context.Context, transport *http.Transport, packet []byte) []byte {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.url, bytes.NewReader(packet))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.EqualFold(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]), "application/dns-message") {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil || len(data) > 65535 {
		return nil
	}
	return data
}

// 每个出口和服务商独用连接池. 直接回传 DNS 应答, 避免跨出口复用解析缓存.
func remote(src net.IP, endpoints []upstream, roots *x509.CertPool) (exchange, func()) {
	var pools []*http.Transport
	for _, endpoint := range endpoints {
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: src}}
		pools = append(pools, &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return d.DialContext(ctx, "tcp4", endpoint.tunnel)
			},
			ForceAttemptHTTP2: true, IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 6,
			MaxResponseHeaderBytes: 16 << 10,
		})
	}
	send := func(ctx context.Context, packet []byte) []byte {
		h, q, ok := question(packet)
		if !ok {
			return nil
		}
		for i, endpoint := range endpoints {
			data := endpoint.query(ctx, pools[i], packet)
			if ah, ok := validReply(data, h, q); ok && !ah.Truncated && (ah.RCode == dnsmessage.RCodeSuccess || ah.RCode == dnsmessage.RCodeNameError) {
				return data
			}
		}
		return nil
	}
	return send, func() {
		for _, pool := range pools {
			pool.CloseIdleConnections()
		}
	}
}

// 分组查询只访问本地控制器. 复用短连接池, 避免每条 DNS 请求都新建一个套接字.
var controller = &http.Transport{MaxConnsPerHost: 8, MaxIdleConnsPerHost: 8, IdleConnTimeout: 30 * time.Second}

func groupEmpty(ctx context.Context, secret, target string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:19091/proxies/"+target, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := controller.RoundTrip(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var status struct{ Now string }
	return resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&status) == nil && status.Now == "DIRECT"
}

// dnsmasq 负责本地缓存、分域转发和系统 DoH. 优先使用 UDP, 收到截断应答后通过 TCP 重试.
func systemDNS(ctx context.Context, packet []byte) []byte {
	if len(packet) <= 1232 {
		resp := plainQuery(ctx, "udp", "127.0.0.1:53", packet)
		if h, _, ok := question(resp); ok && !h.Truncated {
			return resp
		}
	}
	return plainQuery(ctx, "tcp", "127.0.0.1:53", packet)
}

func plainQuery(ctx context.Context, network, address string, packet []byte) []byte {
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, address)
	if err != nil {
		return nil
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	end, _ := ctx.Deadline()
	conn.SetDeadline(end)
	if network == "udp" {
		if _, err := conn.Write(packet); err != nil {
			return nil
		}
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil || n == len(buf) {
			return nil
		}
		return buf[:n]
	}
	buf := binary.BigEndian.AppendUint16(nil, uint16(len(packet)))
	if _, err = conn.Write(append(buf, packet...)); err != nil {
		return nil
	}
	if _, err = io.ReadFull(conn, buf); err != nil {
		return nil
	}
	data := make([]byte, binary.BigEndian.Uint16(buf))
	if _, err = io.ReadFull(conn, data); err != nil {
		return nil
	}
	return data
}
