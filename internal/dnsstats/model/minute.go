// Package model 只包含采样和转发进程之间的轻量数据类型.
package model

import "capybara/internal/layout"

const EnhancedPath = layout.DNS + "/enhanced"

// At 为分钟起点. 三个可用标记分别区分真实的零计数和采集空缺.
type Minute struct {
	At               int64             `json:"at"`
	Rules            bool              `json:"rules"`
	DoH              bool              `json:"doh"`
	Upstream         bool              `json:"upstream"`
	Queries          uint64            `json:"queries"`
	Blocked          uint64            `json:"blocked"`
	Mapped           uint64            `json:"mapped"`
	Allowed          uint64            `json:"allowed"`
	Requests         uint64            `json:"requests"`
	Failures         uint64            `json:"failures"`
	Checks           uint64            `json:"checks"`
	Healthy          uint64            `json:"healthy"`
	LatencyMS        uint64            `json:"latencyMs"`
	LatencyCount     uint64            `json:"latencyCount"`
	Fallbacks        uint64            `json:"fallbacks"`
	FallbackSeconds  uint64            `json:"fallbackSeconds"`
	Sources          map[string]uint64 `json:"sources,omitempty"`
	Hits             map[string]uint64 `json:"hits,omitempty"`
	SubscriptionHits map[string]uint64 `json:"subscriptionHits,omitempty"`
}

type Ranking struct {
	Name  string `json:"name"`
	Count uint64 `json:"count"`
}

// 增强排行只通过本机私有套接字按需读取. 历史归档仅使用 Minutes.
type Snapshot struct {
	StartedAt        int64
	Since            int64
	Token            string
	Minutes          []Minute
	Domains, Devices []Ranking
}
