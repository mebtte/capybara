package proxy

import (
	"reflect"

	"capybara/internal/doh"
	"capybara/internal/openwrt"
)

// 代理配置经 network.uc 发布后回读直连策略. WAN 地址由接口事件动态维护.
func nodeDNSReady(dir string, expected *NodeDNS) bool {
	raw, err := readFile(dir + "/node-dns.json")
	if err != nil {
		return false
	}
	if expected == nil || !expected.Enabled {
		return raw == nil
	}
	var policy struct {
		Config NodeDNS  `json:"config"`
		WAN    []string `json:"wan"`
	}
	return exists(dir+"/dns.ready") && decode(raw, &policy) == nil && reflect.DeepEqual(policy.Config, *expected) &&
		(expected.Fallback || len(policy.WAN) == 0)
}

// NodeDNS 为节点和订阅使用独立的直连上游. 版本和最近解析结果仅随面板状态返回.
type NodeDNS struct {
	Enabled    bool           `json:"enabled"`
	Fallback   bool           `json:"fallback"`
	Strategy   string         `json:"strategy"`
	Providers  []doh.Provider `json:"providers"`
	Revision   string         `json:"revision,omitempty"`
	LastResult string         `json:"lastResult,omitempty"`
}

// 旧配置首次打开时预填阿里 DNS 和腾讯 DNSPod. 只对该项配置计算版本.
func (c Config) nodeDNSState() NodeDNS {
	var settings NodeDNS
	if c.NodeDNS != nil {
		settings = *c.NodeDNS
		settings.Revision, settings.LastResult = "", ""
	} else {
		settings = NodeDNS{Strategy: "ordered", Providers: doh.Default().Providers[:2:2]}
	}
	settings.Revision = openwrt.Revision(settings)
	return settings
}

func readNodeDNSResult(path string) string {
	raw, err := readFile(path)
	if err == nil {
		switch string(raw) {
		case "doh", "wan", "failed":
			return string(raw)
		}
	}
	return ""
}

// 节点连接和订阅更新依赖此解析路径, 因而所有服务商都须使用直连引导地址.
func (d NodeDNS) Valid() bool {
	config := doh.Config{Enabled: d.Enabled, Fallback: d.Fallback, Strategy: d.Strategy, Providers: d.Providers}
	if !config.Valid() {
		return false
	}
	for _, p := range d.Providers {
		if p.Target != "" {
			return false
		}
	}
	return true
}

func (q Command) NodeDNS() NodeDNS {
	return NodeDNS{Enabled: q.Enabled, Fallback: q.Fallback, Strategy: q.Strategy, Providers: q.Providers}
}
