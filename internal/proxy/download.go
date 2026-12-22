package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const (
	// DownloadTimeout 为在线安装预留的下载总时长, 后续依赖安装和启动另计.
	DownloadTimeout = 10 * time.Minute
	downloadIdle    = time.Minute
)

var (
	errDownload        = errors.New("下载 Mihomo 失败, 请检查网络后重试或手动上传")
	errDownloadTimeout = errors.New("下载 Mihomo 超时, 请重试或手动上传")
)

var downloadClient = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) <= 4 && req.URL.Scheme == "https" && req.URL.User == nil {
		switch req.URL.Host {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
			return nil
		}
	}
	return errDownload
}}

func (p *kernelPackage) download(parent context.Context, client *http.Client, version string, out io.Writer, report func(Progress)) error {
	// 总时限覆盖整个请求. 建连和读取期间按实际收到的数据续期, 及时结束卡住的连接.
	ctx, cancel := context.WithTimeout(parent, DownloadTimeout)
	defer cancel()
	idle := time.AfterFunc(downloadIdle, cancel)
	defer idle.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kernelURL(version), nil)
	if err != nil {
		return errDownload
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err == nil {
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK || res.ContentLength >= 0 && res.ContentLength != p.Archive.Size {
			return errDownload
		}
		idle.Reset(downloadIdle)
		body := &downloadReader{Reader: res.Body, size: p.Archive.Size, idle: idle, report: report}
		body.progress()
		result := p.unpack(body, out)
		if body.err == nil || errors.Is(result, ErrStorage) {
			return result
		}
		err = body.err
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	if ctx.Err() != nil || os.IsTimeout(err) {
		return errDownloadTimeout
	}
	return errDownload
}

type downloadReader struct {
	io.Reader
	count, size int64
	idle        *time.Timer
	report      func(Progress)
	err         error
}

func (r *downloadReader) progress() {
	// 轮询读取的进度快照独立于下一次 Read 更新的计数.
	n := min(r.count, r.size)
	r.report(Progress{Message: fmt.Sprintf("正在下载 Mihomo, %d%%", n*100/r.size), Downloaded: &n})
}

func (r *downloadReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.idle.Reset(downloadIdle)
		last := r.count * 100 / r.size
		r.count += int64(n)
		if r.count*100/r.size > last {
			r.progress()
		}
	}
	// gzip 会将底层断流转换为解压错误. 保留传输错误, 同时识别分块响应提前结束.
	if err != nil && (err != io.EOF || r.count < r.size) {
		r.err = err
	}
	return n, err
}
