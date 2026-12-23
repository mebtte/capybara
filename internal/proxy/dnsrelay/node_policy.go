package dnsrelay

import (
	"context"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// 预留时间给内核接收应答及可选的 WAN 重试. 上游无响应时每家都有独立的尝试时间.
const nodeTimeout = 3 * time.Second

type nodePolicy struct {
	strategy string
	servers  []exchange
	last     atomic.Uint32
	wan      exchange
	close    func()
}

// NXDOMAIN 和空记录都是有效答案. 仅在所有直连 DoH 都失败时才允许明文回退.
func nodeAnswer(data []byte, h dnsmessage.Header, q dnsmessage.Question) bool {
	header, ok := validReply(data, h, q)
	if !ok || header.Truncated || (header.RCode != dnsmessage.RCodeSuccess && header.RCode != dnsmessage.RCodeNameError) {
		return false
	}
	var msg dnsmessage.Message
	return msg.Unpack(data) == nil
}

func (p *nodePolicy) encrypted(ctx context.Context, packet []byte, h dnsmessage.Header, q dnsmessage.Question) []byte {
	ctx, cancel := context.WithTimeout(ctx, nodeTimeout)
	defer cancel()
	if p.strategy == "parallel" {
		answers := make(chan []byte, len(p.servers))
		for _, send := range p.servers {
			go func() { answers <- send(ctx, packet) }()
		}
		for range p.servers {
			select {
			case data := <-answers:
				if nodeAnswer(data, h, q) {
					return data
				}
			case <-ctx.Done():
				return nil
			}
		}
		return nil
	}

	first := 0
	if p.strategy == "auto" {
		first = int(p.last.Load())
	}
	end, _ := ctx.Deadline()
	for i := range p.servers {
		// 自动选择先查上次成功的一家, 再按配置顺序尝试其它服务商.
		index := i
		if i == 0 {
			index = first
		} else if i <= first {
			index--
		}
		if ctx.Err() != nil {
			return nil
		}
		wait := time.Until(end) / time.Duration(len(p.servers)-i)
		attempt, stop := context.WithTimeout(ctx, wait)
		data := p.servers[index](attempt, packet)
		stop()
		if nodeAnswer(data, h, q) {
			p.last.Store(uint32(index))
			return data
		}
	}
	return nil
}

func (p *nodePolicy) resolve(ctx context.Context, packet []byte, h dnsmessage.Header, q dnsmessage.Question) ([]byte, string) {
	if data := p.encrypted(ctx, packet, h, q); data != nil {
		return data, "doh"
	}
	if p.wan != nil && ctx.Err() == nil {
		if data := p.wan(ctx, packet); nodeAnswer(data, h, q) {
			return data, "wan"
		}
	}
	return failure(h, q), "failed"
}
