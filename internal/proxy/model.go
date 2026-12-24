// Package proxy 管理 OpenWrt 上独立运行的 Mihomo 和按设备保存的路由策略.
package proxy

import "capybara/internal/layout"

const (
	Root       = layout.Proxy
	Home       = Root + "/data"
	Controller = "127.0.0.1:19091"
)

// Config 只在路由器本地持久化. 订阅 URL 可能包含凭证, 对外仅返回脱敏后的 State.
type Config struct {
	Relay             string            `json:"relay,omitempty"`
	Template          string            `json:"template,omitempty"`
	Secret            string            `json:"secret"`
	Enabled           bool              `json:"enabled"`
	Version           string            `json:"version"`
	Previous          string            `json:"previous,omitempty"`
	Kernel            *kernelPackage    `json:"kernel,omitempty"`
	PreviousKernel    *kernelPackage    `json:"previousKernel,omitempty"`
	Subscriptions     []Subscription    `json:"subscriptions"`
	SubscriptionOrder []string          `json:"subscriptionOrder,omitempty"`
	Groups            []Group           `json:"groups"`
	GroupOrder        []string          `json:"groupOrder,omitempty"`
	Devices           []Device          `json:"devices"`
	Rules             Rules             `json:"rules"`
	RuleIDs           map[string]string `json:"ruleIds,omitempty"`
	NodeDNS           *NodeDNS          `json:"nodeDNS,omitempty"`

	// 卡皮巴拉更新与分流规则更新分别选择出口. 空值表示直连.
	ProgramUpdateTarget string `json:"programUpdateTarget,omitempty"`
}

type State struct {
	Service                   Service        `json:"service"`
	Task                      Task           `json:"task"`
	Subscriptions             []Subscription `json:"subscriptions"`
	SubscriptionOrderRevision string         `json:"subscriptionOrderRevision"`
	Groups                    []Group        `json:"groups"`
	GroupOrderRevision        string         `json:"groupOrderRevision"`
	Devices                   []Device       `json:"devices"`
	Rules                     Rules          `json:"rules"`
	NodeDNS                   NodeDNS        `json:"nodeDNS"`
	ProgramUpdateTarget       string         `json:"programUpdateTarget"`
	ProgramUpdateRevision     string         `json:"programUpdateRevision"`
}

type Service struct {
	Revision        string `json:"revision"`
	PackageRevision string `json:"packageRevision"`
	Installed       bool   `json:"installed"`
	Enabled         bool   `json:"enabled"`
	Running         bool   `json:"running"`
	Version         string `json:"version"`
	Recommended     string `json:"recommended"`
	Latest          string `json:"latest,omitempty"`
	DownloadURL     string `json:"downloadUrl"`
	Size            int64  `json:"size"`
	Rollback        bool   `json:"rollback"`
	Reason          string `json:"reason,omitempty"`
	Upload          uint64 `json:"upload"`
	Download        uint64 `json:"download"`
}

// Progress 是一次进度快照. 仅下载阶段提供已收到的压缩包字节数, 从 0 开始.
type Progress struct {
	Message    string
	Downloaded *int64
}

type Task struct {
	State      string `json:"state"`
	Action     string `json:"action,omitempty"`
	Progress   string `json:"progress,omitempty"`
	Downloaded *int64 `json:"downloaded,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type Subscription struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url,omitempty"`
	Revision    string `json:"revision,omitempty"`
	AutoUpdate  bool   `json:"autoUpdate"`
	UpdateHours int    `json:"updateHours"`
	Nodes       []Node `json:"nodes"`
	Current     string `json:"current,omitempty"`
	UpdatedAt   int64  `json:"updatedAt,omitempty"`
	NextAt      int64  `json:"nextAt,omitempty"`
	ExpiresAt   int64  `json:"expiresAt,omitempty"`
	Used        uint64 `json:"used,omitempty"`
	Total       uint64 `json:"total,omitempty"`
	Error       string `json:"error,omitempty"`
}
type Node struct {
	Name  string `json:"name"`
	Alive bool   `json:"alive"`
	Delay int    `json:"delay"`
}
type Member struct {
	Subscription string `json:"subscription"`
	Node         string `json:"node,omitempty"`
	All          bool   `json:"all,omitempty"`
}
type Group struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Revision            string   `json:"revision,omitempty"`
	Strategy            string   `json:"strategy"`
	Members             []Member `json:"members"`
	Current             string   `json:"current,omitempty"`
	CurrentSubscription string   `json:"currentSubscription,omitempty"`
}
type Device struct {
	MAC      string `json:"mac"`
	Revision string `json:"revision,omitempty"`
	Mode     string `json:"mode"`
	Target   string `json:"target"`
}
type Rules struct {
	Revision       string            `json:"revision,omitempty"`
	Direct         []string          `json:"direct"`
	Proxy          []string          `json:"proxy"`
	Remarks        map[string]string `json:"remarks,omitempty"`
	UpdateTarget   string            `json:"updateTarget,omitempty"`
	UpdateRevision string            `json:"updateRevision,omitempty"`
	UpdatedAt      int64             `json:"updatedAt,omitempty"`
	Error          string            `json:"error,omitempty"`
}
