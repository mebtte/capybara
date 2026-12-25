// Package model 只包含采样和转发进程之间的轻量数据类型.
package model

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
	Domains          map[string]uint64 `json:"domains,omitempty"`
	Devices          map[string]uint64 `json:"devices,omitempty"`
}

type Ranking struct {
	Name  string `json:"name"`
	Count uint64 `json:"count"`
}

// 私有套接字返回进程起点和最近的累计分钟桶, 便于采样器识别重启.
type Snapshot struct {
	StartedAt int64
	Minutes   []Minute
}
