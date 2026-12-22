package webdav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	rulesFile = "proxy-rules.json"
	hostsFile = "hosts.json"
	maxSize   = 512 << 10
)

var (
	ErrMissing = errors.New("WebDAV 文件不存在")
	ErrChanged = errors.New("WebDAV 文件已变化, 请重新同步")
	errETag    = errors.New("WebDAV 需要为文件提供有效的强 ETag")
	errSize    = errors.New("WebDAV 文件超过 512 KiB")
	errRead    = errors.New("读取 WebDAV 文件失败, 请稍后重试")
	errTimeout = errors.New("WebDAV 请求超时或中断, 请稍后重试")
	errNetwork = errors.New("无法连接 WebDAV, 请检查地址, 网络和证书")
)

// 凭据只发往用户配置的服务器. 始终读取原始表示, 使 ETag 适用于后续条件写入.
var client = &http.Client{
	Transport: &http.Transport{
		DisableCompression:     true,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
	},
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c Config) Read(ctx context.Context) ([]byte, string, error) {
	return c.get(ctx, rulesFile)
}

func (c Config) Write(ctx context.Context, data []byte, etag string) error {
	return c.put(ctx, rulesFile, data, etag)
}

func (c Config) ReadHosts(ctx context.Context) ([]byte, string, error) {
	return c.get(ctx, hostsFile)
}

func (c Config) WriteHosts(ctx context.Context, data []byte, etag string) error {
	return c.put(ctx, hostsFile, data, etag)
}

// 只接受一个带引号的强 ETag. 防止弱标签, 通配符或标签列表放宽写入条件.
func strongETag(tag string) bool {
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return false
	}
	for i := 1; i < len(tag)-1; i++ {
		if b := tag[i]; b <= ' ' || b == '"' || b == 0x7f {
			return false
		}
	}
	return true
}

func (c Config) get(ctx context.Context, name string) ([]byte, string, error) {
	resp, err := c.request(ctx, http.MethodGet, name, nil, "")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	tags := resp.Header.Values("ETag")
	if len(tags) != 1 || !strongETag(tags[0]) {
		return nil, "", errETag
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, "", errRead
	}
	if len(data) > maxSize {
		return nil, "", errSize
	}
	return data, tags[0], nil
}

func (c Config) put(ctx context.Context, name string, data []byte, tag string) error {
	if len(data) > maxSize {
		return errSize
	}
	resp, err := c.request(ctx, http.MethodPut, name, data, tag)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c Config) request(ctx context.Context, method, name string, data []byte, tag string) (*http.Response, error) {
	cfg, err := c.Normalize()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, cfg.Address+name, bytes.NewReader(data))
	if err != nil {
		return nil, errAddress
	}
	if cfg.Username != "" {
		req.SetBasicAuth(cfg.Username, cfg.Password)
	}
	req.Header.Set("Cache-Control", "no-cache")
	if method == http.MethodPut {
		req.Header.Set("Content-Type", "application/json")
		switch {
		case tag == "":
			req.Header.Set("If-None-Match", "*")
		case strongETag(tag):
			req.Header.Set("If-Match", tag)
		default:
			return nil, errETag
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		// URL 错误和服务器响应都可能携带私密信息, 仅返回本地提示.
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, errTimeout
		}
		return nil, errNetwork
	}
	code := resp.StatusCode
	if code == http.StatusOK || (code == http.StatusCreated && method == http.MethodPut) ||
		(code == http.StatusNoContent && method != http.MethodGet) {
		return resp, nil
	}
	resp.Body.Close()
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New("WebDAV 认证或授权失败, 请检查账号, 密码和目录权限")
	case http.StatusNotFound:
		if method == http.MethodGet {
			return nil, ErrMissing
		}
		return nil, errors.New("请检查 WebDAV 目录是否存在")
	case http.StatusPreconditionFailed:
		return nil, ErrChanged
	}
	if code >= 300 && code < 400 {
		return nil, errors.New("WebDAV 地址发生重定向, 请直接填写最终目录地址")
	}
	return nil, fmt.Errorf("WebDAV 请求失败, HTTP %d", code)
}
