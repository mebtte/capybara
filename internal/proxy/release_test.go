package proxy

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const kernelReleaseJSON = `{"tag_name":"v1.20.0","draft":false,"prerelease":false,"assets":[
	{"name":"other"},
	{"name":"mihomo-linux-arm64-v1.20.0.gz","size":123,"state":"uploaded",
	"digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	"browser_download_url":"https://other.invalid/download"}
]}`

func TestKernelVersion(t *testing.T) {
	for _, version := range []string{
		"", "1.2.3", "v1.2", "v1.2.3.4", "v1.02.3", "v1.2.-3", "v1.2.3-alpha", "v1.2.3+build",
		"v1.2.3/../../other", "v1.2.3?url=x", "v1.2.3\n", "v1.2.18446744073709551616",
	} {
		if validKernelVersion(version) || kernelURL(version) != "" || newerKernel(version, "v0.0.1") {
			t.Errorf("接受了异常版本 %q", version)
		}
	}
	if !newerKernel("v1.10.0", "v1.9.99") || newerKernel("v1.0.0", "v1.0.0") ||
		newerKernel("v1.9.99", "v1.10.0") || newerKernel("v1.0.0", "unknown") {
		t.Fatal("正式版排序错误")
	}
}

func TestKernelReleaseValidation(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"v1.20.0", "../other"},
		{`"draft":false`, `"draft":true`},
		{`"prerelease":false`, `"prerelease":true`},
		{`"prerelease":false`, `"prerelease":null`},
		{"arm64", "amd64"},
		{"v1.20.0.gz", "v1.20.1.gz"},
		{"other", "mihomo-linux-arm64-v1.20.0.gz"},
		{"uploaded", "open"},
		{"123,", "0,"},
		{"123,", "50331649,"},
		{"digest", "missing"},
		{"sha256:", "md5:"},
		{"sha256:0", "sha256:"},
		{"sha256:0", "sha256:z"},
		{kernelReleaseJSON, kernelReleaseJSON + "{}"},
		{kernelReleaseJSON, kernelReleaseJSON + strings.Repeat(" ", maxKernelMetadata)},
	} {
		data := strings.Replace(kernelReleaseJSON, tc.from, tc.to, 1)
		if r, err := parseKernelRelease([]byte(data)); err != errKernelMetadata || r != (kernelRelease{}) {
			t.Errorf("替换 %.24q 为 %.24q 后返回 %+v, %v", tc.from, tc.to, r, err)
		}
	}
}

func TestLatestKernelRetry(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{
		{404, errKernelMetadata}, {403, errKernelRateLimit}, {429, errKernelRateLimit},
		{502, errKernelCheck}, {302, errKernelCheck}, {200, nil},
	} {
		calls := 0
		client := *downloadClient
		client.Transport = coreRoundTrip(func(req *http.Request) *http.Response {
			calls++
			if req.Method != http.MethodGet || req.URL.String() != "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest" ||
				req.Header.Get("Accept") != "application/vnd.github+json" || req.Header.Get("User-Agent") == "" {
				t.Fatal(req)
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(kernelReleaseJSON)),
				Header: http.Header{"Location": {"https://github.com/other"}}}
		})
		r, err := latestKernel(t.Context(), &client)
		if err != tc.want || calls != 1 {
			t.Fatalf("HTTP %d, 请求 %d 次, 返回 %v", tc.status, calls, err)
		}
		if err == nil && (r.version != "v1.20.0" || r.archive != (release{123, strings.Repeat("0123456789abcdef", 4)}) ||
			kernelURL(r.version) != "https://github.com/MetaCubeX/mihomo/releases/download/v1.20.0/mihomo-linux-arm64-v1.20.0.gz") {
			t.Fatal(r)
		}
	}
}

func TestLatestKernelTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := *downloadClient
		client.Transport = coreRoundTrip(func(req *http.Request) *http.Response {
			<-req.Context().Done()
			return nil
		})
		start := time.Now()
		if _, err := latestKernel(t.Context(), &client); err != context.DeadlineExceeded || time.Since(start) != 10*time.Second {
			t.Fatal(err, time.Since(start))
		}
	})
}

func TestLatestKernelOfficial(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_MIHOMO_LATEST") != "1" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO_LATEST=1 查询官方稳定版")
	}
	r, err := latestKernel(t.Context(), downloadClient)
	if err != nil {
		t.Fatal(err)
	}
	if r.version == recommended && r.archive != officialPackage.Archive {
		t.Fatal("官方安装包与内置校验信息不一致")
	}
	t.Log(r.version, r.archive.Size, kernelURL(r.version))
}
