package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 仅访问自管的本机控制器, 禁用环境代理和跳转. 错误正文可能含订阅凭证, 对外使用固定提示.
var coreHTTP = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       60 * time.Second,
}

type controller struct {
	base, secret string
	http         *http.Client
}

func localController(c Config) controller {
	return controller{"http://" + Controller, c.Secret, coreHTTP}
}

func (api controller) call(ctx context.Context, method, path string, dst any) bool {
	if api.secret == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, method, api.base+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+api.secret)
	resp, err := api.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if dst == nil {
		return resp.StatusCode == http.StatusNoContent
	}
	if resp.StatusCode != http.StatusOK {
		return false
	}
	// /traffic 为持续流, 每次仅消费一帧. 订阅节点的响应同样限制最大读取量.
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(dst) == nil
}

func (api controller) ready(ctx context.Context, version string) bool {
	var info struct {
		Meta    bool
		Version string
	}
	return version != "" && api.call(ctx, http.MethodGet, "/version", &info) && info.Meta &&
		strings.TrimPrefix(info.Version, "v") == strings.TrimPrefix(version, "v")
}

func coreReady(ctx context.Context, c Config) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return localController(c).ready(ctx, c.Version)
}

func coreAction(ctx context.Context, c Config, action, id string) error {
	return localController(c).act(ctx, c, action, id)
}

func (api controller) act(ctx context.Context, c Config, action, id string) error {
	if !c.Enabled || !api.ready(ctx, c.Version) {
		return ErrOffline
	}
	switch action {
	case "refresh", "test":
		if c.subscription(id) < 0 {
			return ErrChanged
		}
		path := "/providers/proxies/src-" + url.PathEscape(id)
		if action == "test" {
			if !api.call(ctx, http.MethodGet, path+"/healthcheck", nil) {
				return errors.New("节点测速未完成, 请稍后重试")
			}
		} else if !api.call(ctx, http.MethodPut, path, nil) {
			return errors.New("订阅更新失败, 请检查订阅地址, 节点内容和网络连接")
		}
	case "refresh-rules":
		for _, rule := range []struct{ name, label string }{{"domain-cn", "域名规则"}, {"ip-cn", "IP 规则"}} {
			if !api.call(ctx, http.MethodPut, "/providers/rules/"+rule.name, nil) {
				if c.Rules.UpdateTarget == "" {
					return errors.New(rule.label + "上次直连更新失败, 可更换出口后重试")
				}
				return errors.New(rule.label + "上次通过代理更新失败, 请检查所选出口的节点和网络连接")
			}
		}
	default:
		return ErrInvalid
	}
	return nil
}
