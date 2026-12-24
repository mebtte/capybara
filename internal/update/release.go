package update

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	apiHost     = "api.github.com"
	releaseHost = "github.com"
	latestURL   = "https://" + apiHost + "/repos/mebtte/capybara/releases/latest"
	maxMetadata = 1 << 20
	maxBinary   = 64 << 20
)

var assetHosts = []string{
	"release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com",
}

// GitHubHosts 供 Mihomo 的程序更新入口复用客户端的目标域名范围.
func GitHubHosts() []string {
	return append([]string{apiHost, releaseHost}, assetHosts...)
}

var (
	ErrNoRelease      = errors.New("update: no public release")
	ErrRateLimit      = errors.New("update: GitHub rate limit")
	ErrInvalidRelease = errors.New("update: invalid release or missing asset")
	ErrNetwork        = errors.New("update: GitHub request failed")
	ErrVerification   = errors.New("update: asset size or digest mismatch")
	ErrStorage        = errors.New("update: cannot write asset")
)

type Release struct {
	Version     string
	Size        int64
	UpgradeFrom string
	digest      [sha256.Size]byte
}

type Client struct {
	http *http.Client
}

type proxyKey struct{}

// WithProxy 仅为本次升级请求指定服务端核对过的 Mihomo 入口. GitHub 的资源跳转继承该上下文.
func WithProxy(ctx context.Context, endpoint *url.URL) context.Context {
	return context.WithValue(ctx, proxyKey{}, endpoint)
}

func requestProxy(r *http.Request) (*url.URL, error) {
	endpoint, _ := r.Context().Value(proxyKey{}).(*url.URL)
	return endpoint, nil
}

func NewClient() *Client {
	// 出口可在检查和下载之间变更. 每次建立新连接, 直连时也只采用本次选择.
	return &Client{http: &http.Client{
		Transport:     &http.Transport{Proxy: requestProxy, DisableKeepAlives: true},
		CheckRedirect: checkRedirect,
	}}
}

// 元数据固定来自目标仓库. 仅允许二进制下载跳转到 GitHub 的 HTTPS 资源域名.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 0 && len(via) <= 3 && via[0].URL.Host == releaseHost &&
		req.URL.Scheme == "https" && req.URL.User == nil && slices.Contains(assetHosts, req.URL.Host) {
		return nil
	}
	return http.ErrUseLastResponse
}

func (c *Client) get(ctx context.Context, target string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, ErrInvalidRelease
	}
	req.Header.Set("User-Agent", "capybara")
	if target == latestURL {
		req.Header.Set("Accept", "application/vnd.github+json")
	} else {
		req.Header.Set("Accept", "application/octet-stream")
		req.Header.Set("Accept-Encoding", "identity")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, cmp.Or(ctx.Err(), ErrNetwork)
	}
	if res.StatusCode == http.StatusOK {
		return res, nil
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		if target == latestURL {
			return nil, ErrNoRelease
		}
		return nil, ErrInvalidRelease
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, ErrRateLimit
	}
	return nil, ErrNetwork
}

// 检查发布和下载时都用已校验的版本标签生成包名.
func assetName(version string) string {
	return "capybara-" + version + "-linux-arm64.tar.gz"
}

func (c *Client) Latest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := c.get(ctx, latestURL)
	if err != nil {
		return Release{}, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxMetadata+1))
	if err != nil {
		return Release{}, cmp.Or(ctx.Err(), ErrNetwork)
	}
	var meta struct {
		Tag        string `json:"tag_name"`
		Body       string
		Draft      bool
		Prerelease bool
		Assets     []struct {
			Name, State, Digest string
			Size                int64
		}
	}
	if len(data) > maxMetadata || json.Unmarshal(data, &meta) != nil || meta.Draft || meta.Prerelease {
		return Release{}, ErrInvalidRelease
	}
	if !IsRelease(meta.Tag) {
		return Release{}, ErrInvalidRelease
	}
	release := Release{UpgradeFrom: upgradeSources(meta.Body)}
	name := assetName(meta.Tag)
	for _, asset := range meta.Assets {
		if asset.Name != name {
			continue
		}
		if release.Version != "" || asset.State != "uploaded" || asset.Size <= 0 || asset.Size > maxBinary {
			return Release{}, ErrInvalidRelease
		}
		digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
		if !ok || len(digest) != sha256.Size*2 {
			return Release{}, ErrInvalidRelease
		}
		if _, err := hex.Decode(release.digest[:], []byte(digest)); err != nil {
			return Release{}, ErrInvalidRelease
		}
		release.Version, release.Size = meta.Tag, asset.Size
	}
	if release.Version == "" {
		return Release{}, ErrInvalidRelease
	}
	return release, nil
}

func parseVersion(tag string) ([3]uint64, bool) {
	var version [3]uint64
	if len(tag) > 255 {
		return version, false
	}
	parts := strings.SplitN(tag, ".", 4)
	if len(parts) != len(version) {
		return version, false
	}
	for index, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return version, false
		}
		version[index] = n
	}
	return version, true
}

// IsRelease 要求本机构建和远端发布使用相同的三段十进制标签格式.
func IsRelease(tag string) bool {
	_, ok := parseVersion(tag)
	return ok
}

// Newer 仅在两个正式版之间比较版本号.
func Newer(latest, current string) bool {
	next, valid := parseVersion(latest)
	if !valid {
		return false
	}
	now, valid := parseVersion(current)
	return valid && slices.Compare(next[:], now[:]) > 0
}
