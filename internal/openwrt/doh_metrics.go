package openwrt

import (
	"context"
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"time"

	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

// 支持 CHAOS 统计的 dnsmasq 可通过本机 TXT 查询返回各上游的累计计数.
// 部分 OpenWrt 构建仅提供全局计数, 此时省略统计, 保留独立探测结果.
func (c *Client) dohMetrics(ctx context.Context, providers []doh.Provider, results []doh.Result) {
	if c.dohRoot != "" || len(results) == 0 || ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", "127.0.0.1:53")
	if err != nil {
		return
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	readDoHMetrics(conn, providers, results)
}

func readDoHMetrics(conn net.Conn, providers []doh.Provider, results []doh.Result) {
	q := dnsmessage.Question{Name: dnsmessage.MustNewName("servers.bind."), Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassCHAOS}
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(rand.Uint32())}, Questions: []dnsmessage.Question{q}}
	packet, err := query.Pack()
	if err != nil {
		return
	}
	if _, err = conn.Write(packet); err != nil {
		return
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	var reply dnsmessage.Message
	if err != nil || reply.Unpack(buf[:n]) != nil || !reply.Response || reply.Truncated ||
		reply.ID != query.ID || reply.RCode != dnsmessage.RCodeSuccess || len(reply.Questions) != 1 || reply.Questions[0] != q {
		return
	}
	for _, answer := range reply.Answers {
		text, ok := answer.Body.(*dnsmessage.TXTResource)
		if ok && answer.Header.Class == q.Class && answer.Header.Name == q.Name {
			applyDoHMetrics(text.TXT, providers, results)
		}
	}
}

// 每条 TXT 为 "地址#端口 查询数 失败数". 按本机实例地址和端口匹配, 跳过分域上游.
func applyDoHMetrics(rows []string, providers []doh.Provider, results []doh.Result) {
	for i := range results {
		want := "127.0.0.1#" + strconv.Itoa(19553+i)
		if providers[i].Target != "" {
			want = "127.0.1." + strconv.Itoa(i+1) + "#19053"
		}
		for _, row := range rows {
			server, counts, ok := strings.Cut(row, " ")
			if !ok || server != want {
				continue
			}
			total, failures, _ := strings.Cut(counts, " ")
			queries, err1 := strconv.ParseUint(total, 10, 32)
			failed, err2 := strconv.ParseUint(failures, 10, 32)
			if err1 == nil && err2 == nil {
				results[i].Queries, results[i].Errors = &queries, &failed
			}
		}
	}
}
