package doh

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
)

const ProxyPort = 19057

// 同一出口在内核, 独立转发器和面板探测中使用同一份本地凭据.
// 域分隔使凭据与管理接口及更新代理相互独立, 只把出口 ID 保存到 DoH 配置.
func ProxyURL(secret, target string) *url.URL {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("doh:" + target))
	return &url.URL{
		Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(ProxyPort),
		User: url.UserPassword(target, hex.EncodeToString(mac.Sum(nil))),
	}
}
