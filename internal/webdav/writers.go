package webdav

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

var errListing = errors.New("WebDAV 需要通过 PROPFIND 列出当前目录的写入标记, 请检查目录权限")

// 每台设备先创建自己的文件再列出申请者. 同时申请时允许双方退让, 只有独占时才能提交.
func (c Config) checkWriters(ctx context.Context, prefix, own string) error {
	names, err := c.listMarkers(ctx, prefix)
	if err != nil {
		return err
	}
	if !names[own] {
		return errRead
	}
	if len(names) != 1 {
		return errWriteLock
	}
	return nil
}

// 只请求当前目录下一层的资源类型, 仅保留匹配前缀的文件名. 列表截断或解析失败时停止写入.
func (c Config) listMarkers(ctx context.Context, prefix string) (map[string]bool, error) {
	const query = `<D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/></D:prop></D:propfind>`
	req, err := c.newRequest(ctx, "PROPFIND", "", []byte(query))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := doRequest(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return nil, errTimeout
		}
		return nil, errNetwork
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		failure := httpFailure{code: resp.StatusCode}
		if Retryable(failure) {
			return nil, failure
		}
		return nil, errListing
	}
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errRead
	}
	if len(body) > limit {
		return nil, errors.New("WebDAV 目录列表超过 2 MiB, 请使用单独的同步目录")
	}
	return markerNames(body, prefix)
}

func markerNames(body []byte, prefix string) (map[string]bool, error) {
	var list struct {
		XMLName xml.Name `xml:"DAV: multistatus"`
		Entries []struct {
			Href   string `xml:"DAV: href"`
			Status string `xml:"DAV: status"`
		} `xml:"DAV: response"`
	}
	if xml.Unmarshal(body, &list) != nil {
		return nil, errListing
	}
	names := make(map[string]bool)
	for _, entry := range list.Entries {
		u, err := url.Parse(strings.TrimSpace(entry.Href))
		if err != nil || u.Path == "" {
			return nil, errListing
		}
		if status := strings.Fields(entry.Status); len(status) != 0 && (len(status) < 2 || status[1] != "200") {
			return nil, errListing
		}
		name := path.Base(u.Path)
		if strings.HasPrefix(name, prefix) {
			names[name] = true
		}
	}
	return names, nil
}
