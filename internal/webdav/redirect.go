package webdav

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

var errRedirect = errors.New("WebDAV 下载重定向异常, 请检查目录地址和 HTTPS 下载链接")

// 原目录可以在局域网内. 跨站下载使用独立连接池, 每次建连时检查 DNS 解析后的实际目标.
var (
	davTransport = &http.Transport{
		DisableCompression:     true,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
	}
	downloadTransport = func() *http.Transport {
		tr := davTransport.Clone()
		tr.DialContext = (&net.Dialer{Control: checkDownloadIP}).DialContext
		return tr
	}()
)

func checkDownloadIP(_, address string, _ syscall.RawConn) error {
	target, err := netip.ParseAddrPort(address)
	ip := target.Addr().Unmap()
	if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("0.0.0.0/8").Contains(ip) {
		return errRedirect
	}
	return nil
}

type fileTransport struct{ origin *url.URL }

func (t fileTransport) sameOrigin(u *url.URL) bool {
	return u.Scheme == t.origin.Scheme && u.Host == t.origin.Host
}

func (t fileTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.sameOrigin(req.URL) {
		return davTransport.RoundTrip(req)
	}
	return downloadTransport.RoundTrip(req)
}

func (t fileTransport) checkRedirect(req *http.Request, via []*http.Request) error {
	// 301/302 会把 PUT 和 DELETE 转成 GET, 必须按最初的方法判断.
	if via[0].Method != http.MethodGet || len(via) > 3 || req.URL.User != nil || req.URL.Hostname() == "" {
		return http.ErrUseLastResponse
	}
	// 每跳清理上一个签名链接. 跨站后只允许匿名 HTTPS 下载, 防止回跳时恢复认证头.
	req.Header.Del("Referer")
	if t.sameOrigin(req.URL) {
		if !t.sameOrigin(via[len(via)-1].URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	if req.URL.Scheme != "https" {
		return http.ErrUseLastResponse
	}
	req.Header = http.Header{"Cache-Control": {"no-cache"}}
	return nil
}

func doRequest(req *http.Request) (*http.Response, error) {
	tr := fileTransport{origin: req.URL}
	client := http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: tr.checkRedirect}
	return client.Do(req)
}
