package dnsrelay

import (
	"context"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	filter "capybara/internal/dnsrules/runtime"
	"golang.org/x/net/dns/dnsmessage"
)

type directPolicy interface {
	Allows(netip.Addr) bool
	Resolve(netip.Addr, dnsmessage.Header, dnsmessage.Question) []byte
}

// 局域网查询保留原报文转发给 dnsmasq. 代理设备单独查询本机规则,
// 未命中时由原设备策略选择出口, 保持代理解析和系统解析隔离.
func directRules(service directPolicy, system exchange) func(context.Context, netip.Addr, []byte) []byte {
	return func(ctx context.Context, peer netip.Addr, packet []byte) []byte {
		h, q, ok := question(packet)
		if !ok || h.Response || !service.Allows(peer) {
			return nil
		}
		if reply := service.Resolve(peer, h, q); reply != nil {
			return reply
		}
		if reply := system(ctx, packet); len(reply) > 0 {
			if _, ok := validReply(reply, h, q); ok {
				return reply
			}
		}
		return failure(h, q)
	}
}

func RunRules(ctx context.Context) error {
	// 首次加载大型订阅时也接收接口事件, 就绪后补做一次核对.
	events := make(chan os.Signal, 1)
	signal.Notify(events, syscall.SIGHUP)
	defer signal.Stop(events)
	listener, err := listenRelay(filter.Listener)
	if err != nil {
		return err
	}
	// 两种套接字都成功绑定后才允许改写 53 端口. 关闭时清理本服务的独立表.
	defer listener.tcp.Close()
	defer listener.udp.Close()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		filter.Cleanup(cleanup)
	}()
	service, err := filter.Start(ctx)
	if err != nil {
		return err
	}
	defer service.Close()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); service.Watch(ctx, events) }()
	listener.resolve = directRules(service, systemDNS)
	err = listener.run(ctx)
	cancel()
	<-done
	return err
}
