package dnsrules

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const maxFeedBytes = 16 << 20

var (
	errFeedTarget = errors.New("请核对域名规则订阅的代理出口和运行状态")
	errFeedURL    = errors.New("请核对订阅地址和重定向目标")
	errFeedSize   = errors.New("订阅内容超过 16 MiB, 请选择精简版规则")
)

// FeedProxy 与系统加密 DNS 复用按出口认证的本机 HTTP 入口, 空分组由代理拒绝.
type FeedProxy interface {
	LockDoHOutlets(context.Context, []string, bool) (map[string]*url.URL, func(), error)
}

// LockFeedTargets 保存设置时只核对引用. 调用方在提交后释放锁, 使并发删除能读取最新配置.
func LockFeedTargets(ctx context.Context, p FeedProxy, ids []string) (func(), error) {
	if len(ids) == 0 {
		return func() {}, nil
	}
	if p == nil {
		return nil, errFeedTarget
	}
	outlets, release, err := p.LockDoHOutlets(ctx, ids, false)
	if err != nil {
		return nil, errFeedTarget
	}
	for _, id := range ids {
		if outlets[id] == nil {
			release()
			return nil, errFeedTarget
		}
	}
	return release, nil
}

func publicFeedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Zone() == "" && ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && !netip.MustParsePrefix("0.0.0.0/8").Contains(ip)
}

func validFeedURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || u.User != nil || u.Scheme != "https" && u.Scheme != "http" ||
		strings.ContainsAny(raw, "#\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return publicFeedIP(ip)
	}
	host, err := NormalizeName(u.Hostname())
	if err != nil || !strings.Contains(host, ".") {
		return false
	}
	for _, suffix := range []string{".localhost", ".local", ".lan", ".home.arpa"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

// 在连接实际目标时再次判断公网地址, 包括解析得到的每个 IP 和每一跳重定向.
func checkFeedIP(_, address string, _ syscall.RawConn) error {
	target, err := netip.ParseAddrPort(address)
	if err != nil || !publicFeedIP(target.Addr()) {
		return errFeedURL
	}
	return nil
}

func feedRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 3 || !validFeedURL(req.URL.String()) ||
		req.URL.Scheme != "https" && (via[len(via)-1].URL.Scheme == "https" || via[0].URL.Host != req.URL.Host) {
		return errFeedURL
	}
	req.Header.Del("Referer")
	return nil
}

func feedClient(ctx context.Context, p FeedProxy, id string) (*http.Client, error) {
	tr := &http.Transport{ForceAttemptHTTP2: true, MaxResponseHeaderBytes: 32 << 10}
	if id == "" {
		tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, Control: checkFeedIP}).DialContext
	} else {
		if p == nil {
			return nil, errFeedTarget
		}
		outlets, release, err := p.LockDoHOutlets(ctx, []string{id}, true)
		if err != nil {
			return nil, errFeedTarget
		}
		// 密钥只在本次请求内使用. 网络下载期间允许操作其它代理设置.
		release()
		u := outlets[id]
		if u == nil || u.Scheme != "http" || u.Port() == "" || u.User.Username() != id {
			return nil, errFeedTarget
		}
		ip, err := netip.ParseAddr(u.Hostname())
		if password, _ := u.User.Password(); err != nil || !ip.IsLoopback() || password == "" {
			return nil, errFeedTarget
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: tr, CheckRedirect: feedRedirect, Timeout: 90 * time.Second}, nil
}

// Fetch 只返回经过解析和校验的新规则. 报错信息使用固定文案, 保护链接中的令牌.
func Fetch(ctx context.Context, p FeedProxy, s Subscription) ([]Rule, int, error) {
	if err := ValidateSubscription(s); err != nil {
		return nil, 0, err
	}
	client, err := feedClient(ctx, p, s.Target)
	if err != nil {
		return nil, 0, err
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, 0, errFeedURL
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if errors.Is(err, errFeedURL) {
			return nil, 0, errFeedURL
		}
		return nil, 0, errors.New("规则下载失败, 请核对订阅地址和请求出口")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("规则下载失败 (HTTP %d)", resp.StatusCode)
	}
	if resp.ContentLength > maxFeedBytes {
		return nil, 0, errFeedSize
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return nil, 0, errors.New("下载内容为网页, 请使用规则文件直链")
	}
	return parseFeed(ctx, resp.Body, s.Format, s.Action)
}
