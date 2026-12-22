package proxy

import (
	"embed"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

//go:embed rules/*.mrs
var initialRules embed.FS

const dailyInterval = 86400

// 只在首次启用时补齐规则. 缺少公网时也能加载, 后续更新交给独立的 Mihomo 服务.
func seedRules(home string) error {
	for _, name := range []string{"domain-cn", "ip-cn"} {
		dst := filepath.Join(home, name+".mrs")
		if stat, err := os.Lstat(dst); err == nil {
			if !stat.Mode().IsRegular() {
				return errors.New("分流规则文件路径冲突")
			}
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		data, err := initialRules.ReadFile("rules/" + name + ".mrs")
		if err != nil {
			return err
		}
		if err := atomicWrite(dst, data, true); err != nil {
			return err
		}
	}
	return nil
}

func cnRule(name, behavior, source, target string) coreMap {
	return coreMap{
		"type": "http", "proxy": target, "behavior": behavior, "format": "mrs",
		"url":  "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/" + source + "/cn.mrs",
		"path": "./" + name + ".mrs", "interval": dailyInterval, "size-limit": 8 << 20,
	}
}

// 规则只保存一次, 订阅或分组的智能分流子规则按优先级引用相同的规则集合.
func coreRules(rules Rules, target string) (coreMap, []string, []string) {
	providers := coreMap{
		"domain-cn": cnRule("domain-cn", "domain", "geosite", target),
		"ip-cn":     cnRule("ip-cn", "ipcidr", "geoip", target),
	}
	direct := customRules(providers, "direct", rules.Direct)
	proxy := customRules(providers, "proxy", rules.Proxy)
	return providers, direct, proxy
}

func customRules(providers coreMap, kind string, values []string) []string {
	var domains, prefixes, names []string
	for _, value := range values {
		if ip, err := netip.ParseAddr(value); err == nil {
			prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()).String())
		} else if prefix, err := netip.ParsePrefix(value); err == nil {
			prefixes = append(prefixes, prefix.Masked().String())
		} else {
			domains = append(domains, "+."+strings.TrimPrefix(value, "*."))
		}
	}
	for _, item := range []struct {
		behavior string
		payload  []string
	}{{"domain", domains}, {"ipcidr", prefixes}} {
		if len(item.payload) > 0 {
			name := kind + "-" + item.behavior
			providers[name] = coreMap{"type": "inline", "behavior": item.behavior, "payload": item.payload}
			names = append(names, name)
		}
	}
	return names
}

func addCoreTarget(subs coreMap, target string, direct, proxy []string) {
	var smart []string
	for _, rule := range direct {
		smart = append(smart, "RULE-SET,"+rule+",DIRECT")
	}
	for _, rule := range proxy {
		smart = append(smart, "RULE-SET,"+rule+","+target)
	}
	subs["smart-"+target] = append(smart, "RULE-SET,domain-cn,DIRECT", "RULE-SET,ip-cn,DIRECT", "MATCH,"+target)
	subs["global-"+target] = []string{"MATCH," + target}
}
