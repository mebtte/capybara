package proxy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"

	"capybara/internal/update"
)

const programUpdatePort = 19056

// 入口和本机更新客户端使用同一份派生凭据. 出口切换后, 旧请求须重新确认出口.
func programProxyURL(c Config) *url.URL {
	if c.ProgramUpdateTarget == "" {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(c.Secret))
	mac.Write([]byte("program-update:" + c.ProgramUpdateTarget))
	return &url.URL{
		Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(programUpdatePort),
		User: url.UserPassword("capybara", hex.EncodeToString(mac.Sum(nil))),
	}
}

func configureProgramUpdate(main coreMap, c Config) error {
	proxy := programProxyURL(c)
	if proxy == nil {
		return nil
	}
	target := c.ProgramUpdateTarget
	if c.Secret == "" || !c.hasOutlet(target) {
		return ErrInvalid
	}
	if i := c.group(target); i >= 0 {
		// 设备使用原分组. 更新专用分组沿用相同的成员与策略, 变空时拒绝连接.
		g := c.Groups[i]
		target = "program-update"
		g.ID = target
		groups := main["proxy-groups"].([]coreMap)
		main["proxy-groups"] = append(groups, localGroup(g, main["proxy-providers"].(coreMap), "REJECT"))
	}
	password, _ := proxy.User.Password()
	listeners, _ := main["listeners"].([]coreMap)
	main["listeners"] = append(listeners, coreMap{
		"name": "program-update", "type": "http", "listen": proxy.Hostname(), "port": programUpdatePort,
		"users": []coreMap{{"username": proxy.User.Username(), "password": password}}, "rule": "program-update",
	})
	// 与更新客户端允许的发布接口, 压缩包及其重定向域名保持一致.
	var rules []string
	for _, host := range update.GitHubHosts() {
		rules = append(rules, "AND,((DST-PORT,443),(DOMAIN,"+host+")),"+target)
	}
	main["sub-rules"].(coreMap)["program-update"] = append(rules, "MATCH,REJECT")
	return nil
}
