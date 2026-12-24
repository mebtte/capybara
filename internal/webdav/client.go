package webdav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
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

// 任务包含脚本正文, 代理分组最多可引用 64 * 256 个节点.
func fileLimit(name string) (int, error) {
	if name == ProxyOutlets.file() {
		return 4 << 20, errors.New("WebDAV 代理订阅与分组超过 4 MiB")
	}
	if name == Tasks.file() {
		return 4 << 20, errors.New("WebDAV 任务备份超过 4 MiB")
	}
	return maxSize, errSize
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
	// 123 云盘在最初的 302 中返回文件版本. 中间跳转和下载站的标签可能属于其他资源.
	original := resp
	for original.Request.Response != nil {
		original = original.Request.Response
	}
	if source := original.Header.Values("ETag"); len(source) > 0 {
		tags = source
	}
	if len(tags) != 1 || !strongETag(tags[0]) {
		return nil, "", errETag
	}
	limit, sizeErr := fileLimit(name)
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, "", errRead
	}
	if len(data) > limit {
		return nil, "", sizeErr
	}
	return data, tags[0], nil
}

func (c Config) put(ctx context.Context, name string, data []byte, tag string) error {
	if limit, sizeErr := fileLimit(name); len(data) > limit {
		return sizeErr
	}
	resp, err := c.request(ctx, http.MethodPut, name, data, tag)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c Config) newRequest(ctx context.Context, method, name string, data []byte) (*http.Request, error) {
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
	return req, nil
}

type httpFailure struct {
	code     int
	download bool
}

func (e httpFailure) Error() string {
	if e.download {
		return fmt.Sprintf("WebDAV 文件下载失败, HTTP %d, 请重试", e.code)
	}
	return fmt.Sprintf("WebDAV 请求失败, HTTP %d", e.code)
}

// 临时的网络故障可交给短间隔恢复调度器. 权限和文件格式问题由用户在面板处理.
func Retryable(err error) bool {
	var httpErr httpFailure
	return errors.Is(err, errNetwork) || errors.Is(err, errRead) || errors.Is(err, errTimeout) ||
		errors.Is(err, ErrChanged) || errors.Is(err, errWriteLock) ||
		errors.As(err, &httpErr) && (httpErr.code >= 500 || httpErr.code == http.StatusTooManyRequests || httpErr.code == http.StatusRequestTimeout)
}

func (c Config) request(ctx context.Context, method, name string, data []byte, tag string) (*http.Response, error) {
	req, err := c.newRequest(ctx, method, name, data)
	if err != nil {
		return nil, err
	}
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
	resp, err := doRequest(req)
	if err != nil {
		// URL 错误和服务器响应都可能携带私密信息, 仅返回本地提示.
		if errors.Is(err, errRedirect) {
			return nil, errRedirect
		}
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
	if code >= 300 && code < 400 {
		if method == http.MethodGet {
			return nil, errRedirect
		}
		return nil, errors.New("WebDAV 写入或删除请求发生重定向, 请填写最终目录地址")
	}
	// 签名链接失效时的 404 只表示下载失败. 远端文件是否存在由原目录确认.
	if resp.Request.Response != nil {
		return nil, httpFailure{code: code, download: true}
	}
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New("WebDAV 认证或授权失败, 请检查账号, 密码和目录权限")
	case http.StatusNotFound:
		if method == http.MethodGet || method == http.MethodDelete {
			return nil, ErrMissing
		}
		return nil, errors.New("请检查 WebDAV 目录是否存在")
	case http.StatusPreconditionFailed:
		return nil, ErrChanged
	}
	return nil, httpFailure{code: code}
}
