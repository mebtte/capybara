package model

// DoHState 是相邻采样之间的本机游标. 服务商由配置代次和下标标识.
type DoHState struct {
	At           int64        `json:"at"`
	Generation   string       `json:"generation"`
	Epoch        int64        `json:"epoch,omitempty"`
	Serial       int64        `json:"serial,omitempty"`
	CheckedAt    int64        `json:"checkedAt"`
	Fallback     bool         `json:"fallback,omitempty"`
	CounterEpoch string       `json:"counterEpoch,omitempty"`
	Counters     []DoHCounter `json:"counters,omitempty"`
}

// RelayStats 是代理转发器的只读快照. Generation 标识配置, Epoch 标识本次计数周期.
type RelayStats struct {
	Generation string       `json:"generation"`
	Epoch      string       `json:"epoch"`
	Counters   []DoHCounter `json:"counters"`
}

const RelaySocket = "doh-stats.sock"

type DoHCounter struct {
	Queries uint64 `json:"queries"`
	Errors  uint64 `json:"errors"`
}
