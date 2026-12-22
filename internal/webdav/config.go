// Package webdav 负责同一 WebDAV 目录内的分流规则, 域名映射和连接测试.
package webdav

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// Config 仅供路由器本地使用, 管理接口单独生成脱敏后的响应.
type Config struct {
	Address  string `json:"address"`
	Username string `json:"username"`
	Password string `json:"password"`
}

var errAddress = errors.New("请填写完整的 HTTP 或 HTTPS WebDAV 目录地址, 账号和密码请单独填写")

func (c Config) Normalize() (Config, error) {
	raw := strings.TrimSpace(c.Address)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(raw, "?#") || strings.Contains(u.Path, "\\") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return Config{}, errAddress
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return Config{}, errAddress
		}
	}
	for part := range strings.SplitSeq(u.Path, "/") {
		if part == "." || part == ".." {
			return Config{}, errAddress
		}
	}
	// 保留用户填写的目录及其转义, 文件名始终直接追加在此目录下.
	c.Address = strings.TrimSuffix(u.String(), "/") + "/"
	if len(c.Address) > 4096 {
		return Config{}, errAddress
	}
	if len(c.Username) > 512 || len(c.Password) > 4096 || strings.Contains(c.Username, ":") ||
		(c.Username == "" && c.Password != "") || strings.IndexFunc(c.Username, unicode.IsControl) >= 0 ||
		strings.IndexFunc(c.Password, unicode.IsControl) >= 0 {
		return Config{}, errors.New("请检查 WebDAV 用户名和密码")
	}
	return c, nil
}
