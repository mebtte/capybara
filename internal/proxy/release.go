package proxy

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"capybara/internal/update"
)

const (
	kernelLatestURL   = "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"
	maxKernelMetadata = 1 << 20
	maxArchiveSize    = 48 << 20
)

var (
	errKernelCheck     = errors.New("检查 Mihomo 更新失败, 请检查网络后重试")
	errKernelRateLimit = errors.New("GitHub 请求次数已达上限, 请稍后重试")
	errKernelMetadata  = errors.New("未找到可校验的 Mihomo Linux ARM64 稳定版安装包")
)

type kernelRelease struct {
	version string
	archive release
}

// 标签同时用于下载地址和本地文件名, 每个版本只接受一种三段十进制写法.
func validKernelVersion(version string) bool {
	tag, ok := strings.CutPrefix(version, "v")
	if !ok || !update.IsRelease(tag) {
		return false
	}
	for part := range strings.SplitSeq(tag, ".") {
		if len(part) > 1 && part[0] == '0' {
			return false
		}
	}
	return true
}

func newerKernel(next, current string) bool {
	return validKernelVersion(next) && validKernelVersion(current) && update.Newer(next[1:], current[1:])
}

func kernelAsset(version string) string {
	return "mihomo-linux-arm64-" + version + ".gz"
}

func kernelURL(version string) string {
	if !validKernelVersion(version) {
		return ""
	}
	return "https://github.com/MetaCubeX/mihomo/releases/download/" + version + "/" + kernelAsset(version)
}

func latestKernel(ctx context.Context, client *http.Client) (kernelRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kernelLatestURL, nil)
	if err != nil {
		return kernelRelease{}, errKernelCheck
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "capybara")
	// 仅信任官方仓库直接返回的发布信息. 二进制下载另用资源域名跳转规则.
	api := *client
	api.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := api.Do(req)
	if err != nil {
		return kernelRelease{}, cmp.Or(ctx.Err(), errKernelCheck)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		return kernelRelease{}, errKernelRateLimit
	case http.StatusNotFound:
		return kernelRelease{}, errKernelMetadata
	default:
		return kernelRelease{}, errKernelCheck
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxKernelMetadata+1))
	if err != nil {
		return kernelRelease{}, cmp.Or(ctx.Err(), errKernelCheck)
	}
	return parseKernelRelease(data)
}

func parseKernelRelease(data []byte) (kernelRelease, error) {
	var meta struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease *bool
		Assets            []struct {
			Name, State, Digest string
			Size                int64
		}
	}
	if len(data) > maxKernelMetadata || json.Unmarshal(data, &meta) != nil ||
		meta.Draft == nil || *meta.Draft || meta.Prerelease == nil || *meta.Prerelease || !validKernelVersion(meta.Tag) {
		return kernelRelease{}, errKernelMetadata
	}
	var result kernelRelease
	name := kernelAsset(meta.Tag)
	for _, asset := range meta.Assets {
		if asset.Name != name {
			continue
		}
		digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
		if result.version != "" || asset.State != "uploaded" || asset.Size <= 0 || asset.Size > maxArchiveSize ||
			!ok || !keyPattern.MatchString(digest) {
			return kernelRelease{}, errKernelMetadata
		}
		result = kernelRelease{version: meta.Tag, archive: release{asset.Size, digest}}
	}
	if result.version == "" {
		return kernelRelease{}, errKernelMetadata
	}
	return result, nil
}
