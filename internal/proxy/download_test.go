package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
)

func kernelClient(t *testing.T, body func(context.Context) io.Reader) *http.Client {
	t.Helper()
	client := *downloadClient
	client.Transport = coreRoundTrip(func(req *http.Request) *http.Response {
		if req.URL.String() != kernelURL(recommended) || req.Header.Get("Accept-Encoding") != "identity" {
			t.Fatal("下载地址或压缩编码已变化")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body(req.Context())), ContentLength: -1}
	})
	return &client
}

type slowKernel struct {
	ctx   context.Context
	data  []byte
	step  int
	delay time.Duration
}

func (s *slowKernel) Read(p []byte) (int, error) {
	if len(s.data) == 0 {
		return 0, io.EOF
	}
	select {
	case <-s.ctx.Done():
		return 0, s.ctx.Err()
	case <-time.After(s.delay):
		n := copy(p, s.data[:min(s.step, len(s.data))])
		s.data = s.data[n:]
		return n, nil
	}
}

func TestProxyDownloadTimeout(t *testing.T) {
	pkg, data, payload := testKernelPackage(t)
	for _, tc := range []struct {
		name           string
		step           int
		delay, elapsed time.Duration
		want           error
	}{
		// 每 30 秒读一小段, 完整包下载超过旧版 150 秒的总时限.
		{"slow", 6, 30 * time.Second, time.Duration((len(data)+5)/6) * 30 * time.Second, nil},
		{"idle", 1, 2 * downloadIdle, downloadIdle, errDownloadTimeout},
		{"total", 1, 40 * time.Second, DownloadTimeout, errDownloadTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := kernelClient(t, func(ctx context.Context) io.Reader {
					return &slowKernel{ctx, data, tc.step, tc.delay}
				})
				var out bytes.Buffer
				var reports []Progress
				start := time.Now()
				err := pkg.download(t.Context(), client, recommended, &out, func(p Progress) { reports = append(reports, p) })
				if !errors.Is(err, tc.want) || time.Since(start) != tc.elapsed {
					t.Fatalf("elapsed %s, error %v", time.Since(start), err)
				}
				if len(reports) == 0 {
					t.Fatal("缺少下载进度")
				}
				for i, p := range reports {
					expected := min(i*tc.step, len(data))
					if p.Downloaded == nil || *p.Downloaded != int64(expected) {
						t.Fatalf("第 %d 次进度应为 %d 字节, 收到 %v", i, expected, p)
					}
				}
				last := reports[len(reports)-1]
				if err == nil && (!bytes.Equal(out.Bytes(), payload) || *last.Downloaded != pkg.Archive.Size || !strings.HasSuffix(last.Message, "100%")) {
					t.Fatal(last, out.String())
				}
			})
		})
	}
}

type failedKernelWrite struct{}

func (failedKernelWrite) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestProxyDownloadFailure(t *testing.T) {
	pkg, data, _ := testKernelPackage(t)
	changed := bytes.Clone(data)
	changed[4]++ // 只修改 gzip 时间戳, 保留相同的解压内容.
	for _, tc := range []struct {
		name string
		body io.Reader
		out  io.Writer
		want error
	}{
		{"header timeout", iotest.ErrReader(context.DeadlineExceeded), io.Discard, errDownloadTimeout},
		{"broken stream", io.MultiReader(bytes.NewReader(data[:20]), iotest.ErrReader(io.ErrUnexpectedEOF)), io.Discard, errDownload},
		{"early EOF", bytes.NewReader(data[:len(data)-1]), io.Discard, errDownload},
		{"wrong digest", bytes.NewReader(changed), io.Discard, ErrPackage},
		{"write", bytes.NewReader(data), failedKernelWrite{}, ErrStorage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := kernelClient(t, func(context.Context) io.Reader { return tc.body })
			if err := pkg.download(t.Context(), client, recommended, tc.out, func(Progress) {}); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestKernelRedirect(t *testing.T) {
	for _, tc := range []struct {
		url string
		ok  bool
	}{
		{"https://release-assets.githubusercontent.com/mihomo", true},
		{"https://github.com/MetaCubeX/mihomo/releases", true},
		{"http://release-assets.githubusercontent.com/file", false},
		{"https://guest@github.com/file", false},
		{"https://example.githubusercontent.com/file", false},
		{"https://github.com:9999/file", false},
	} {
		req, err := http.NewRequest(http.MethodGet, tc.url, nil)
		if err != nil || (downloadClient.CheckRedirect(req, nil) == nil) != tc.ok {
			t.Fatal(tc.url, err)
		}
	}
}
