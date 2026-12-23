package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"syscall"
	"time"

	"capybara/internal/dnsrules"
	"golang.org/x/net/dns/dnsmessage"
)

type result struct {
	dnsrules.Rule
	Source string `json:"source,omitempty"`
}

var unavailable = errors.New("请检查本机域名规则服务")
var legacySocket = errors.New("兼容旧版域名规则查询")

// 单个零前缀仍用于面板查询. 两个零前缀保留给带来源地址的查询和统计读取.
const (
	peerQuery  = 1
	peerLocal  = 2
	statsQuery = 3
	accepted   = 1
)

func exchange(ctx context.Context, path string, request []byte, reply any, limit int64, confirm bool) error {
	if st, err := os.Lstat(path); err != nil || st.Mode()&os.ModeSocket == 0 {
		return unavailable
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return unavailable
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	end, _ := ctx.Deadline()
	c.SetDeadline(end)
	if _, err = c.Write(request); err != nil {
		return unavailable
	}
	if confirm {
		var ack [1]byte
		_, err = io.ReadFull(c, ack[:])
		if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || err == nil && ack[0] != accepted {
			return legacySocket
		}
		if err != nil {
			return unavailable
		}
	}
	if json.NewDecoder(io.LimitReader(c, limit)).Decode(reply) != nil {
		return unavailable
	}
	return nil
}

func lookup(ctx context.Context, path, name string, explain bool) (result, error) {
	if len(name) == 0 || len(name) > 255 {
		return result{}, unavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	request := []byte{0, byte(len(name))}
	if !explain {
		request = request[1:]
	}
	var r result
	if exchange(ctx, path, append(request, name...), &r, 2048, false) != nil || explain && r.Action == "" {
		return result{}, unavailable
	}
	return r, nil
}

// 匹配器保留在独立进程中, 单次诊断查询使用和设备解析一致的快照.
func Explain(ctx context.Context, name string) (dnsrules.Rule, string, error) {
	r, err := lookup(ctx, Dir+"/"+Socket, name, true)
	return r.Rule, r.Source, err
}

// 套接字超时, 服务重启或放行时由现有代理继续按原策略选择出口.
func Proxy(ctx context.Context, path string, peer netip.Addr, h dnsmessage.Header, q dnsmessage.Question, local bool) []byte {
	name := q.Name.String()
	if !peer.IsValid() || len(name) == 0 || len(name) > 255 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	request := make([]byte, 20, 20+len(name))
	request[2] = peerQuery
	if local {
		request[2] = peerLocal
	}
	addr := peer.As16()
	copy(request[3:], addr[:])
	request[19] = byte(len(name))
	var r result
	err := exchange(ctx, path, append(request, name...), &r, 2048, true)
	if local {
		return nil
	}
	// 新服务在计数前确认协议. 收到确认后即使应答丢失也不会重发同一查询.
	if errors.Is(err, legacySocket) {
		r, err = lookup(ctx, path, name, false)
	}
	if err != nil {
		return nil
	}
	return Answer(h, q, r.Rule)
}
