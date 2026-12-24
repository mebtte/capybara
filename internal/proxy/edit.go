package proxy

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"capybara/internal/doh"
	"capybara/internal/openwrt"
)

var (
	ErrConflict   = errors.New("代理文件已被修改, 请核对后重试")
	ErrChanged    = errors.New("代理设置已变化, 请核对最新状态后重新确认")
	ErrBusy       = errors.New("正在处理代理设置, 请稍后重试")
	ErrInvalid    = errors.New("请检查代理设置")
	ErrReferenced = errors.New("设备, 本地分组, 分流规则更新或卡皮巴拉更新仍在使用此出口, 请先修改相应设置")
	ErrOffline    = errors.New("请先安装并启动代理服务")
)

// Command 中的 ID 指向稳定资源, 名称仅用于展示. 新建使用空 ID 和空版本.
type Command struct {
	Action      string     `json:"action"`
	Revision    string     `json:"revision"`
	ID          string     `json:"id"`
	IDs         []string   `json:"ids"`
	Name        string     `json:"name"`
	URL         string     `json:"url"`
	AutoUpdate  *bool      `json:"autoUpdate"`
	UpdateHours *int       `json:"updateHours"`
	Strategy    string     `json:"strategy"`
	Members     []Member   `json:"members"`
	MAC         string     `json:"mac"`
	Mode        string     `json:"mode"`
	Target      string     `json:"target"`
	Direct      []string   `json:"direct"`
	Proxy       []string   `json:"proxy"`
	Original    *RuleEntry `json:"original"`
	Value       string     `json:"value"`
	Remark      *string    `json:"remark,omitempty"`
	syncIDs     map[string]string
	syncRemarks map[string]string

	Enabled   bool           `json:"enabled"`
	Fallback  bool           `json:"fallback"`
	Providers []doh.Provider `json:"providers"`
}

func randomHex(n int) string {
	data := make([]byte, n)
	rand.Read(data)
	return hex.EncodeToString(data)
}

func (c Config) subscription(id string) int {
	return slices.IndexFunc(c.Subscriptions, func(s Subscription) bool { return s.ID == id })
}
func (c Config) group(id string) int {
	return slices.IndexFunc(c.Groups, func(g Group) bool { return g.ID == id })
}
func (c Config) hasOutlet(id string) bool {
	return c.subscription(id) >= 0 || c.group(id) >= 0
}
func (c Config) device(mac string) int {
	return slices.IndexFunc(c.Devices, func(d Device) bool { return d.MAC == mac })
}
func (c Config) serviceRevision() string {
	// 卸载会把程序更新切回直连, 用户确认期间需保护另一端新选的出口.
	return openwrt.Revision([]any{c.Version, c.Previous, c.Enabled, c.ProgramUpdateTarget})
}

// 自定义列表和规则库下载出口分别保存. 手动刷新只需核对用户看到的下载出口.
func (r Rules) customRevision() string {
	return openwrt.Revision(Rules{Direct: r.Direct, Proxy: r.Proxy, Remarks: r.Remarks})
}

// 各设备独立核对, 订阅定时更新后的节点和延迟等运行值不参与配置版本.
func (c Config) check(q Command) error {
	var expected string
	switch q.Action {
	case "subscription", "group", "delete", "refresh", "test":
		if i := c.subscription(q.ID); i >= 0 && q.Action != "group" {
			expected = openwrt.Revision(c.Subscriptions[i])
		} else if i := c.group(q.ID); i >= 0 && (q.Action == "group" || q.Action == "delete") {
			expected = openwrt.Revision(c.Groups[i])
		} else if q.ID != "" || (q.Action != "group" && q.Action != "subscription") {
			return ErrChanged
		}
	case "subscription-order":
		expected = openwrt.Revision(outletIDs(c.Subscriptions, c.SubscriptionOrder))
	case "group-order":
		expected = openwrt.Revision(outletIDs(c.Groups, c.GroupOrder))
	case "device":
		if i := c.device(openwrt.DeviceMAC(q.MAC)); i >= 0 {
			expected = openwrt.Revision(c.Devices[i])
		}
	case "rules":
		expected = c.Rules.customRevision()
		if q.syncIDs != nil {
			expected = openwrt.Revision(c.syncRules())
		}
	case "rule", "delete-rule":
		return c.Rules.checkEntry(q)
	case "rule-update-target", "refresh-rules":
		expected = openwrt.Revision(c.Rules.UpdateTarget)
	case "program-update-target":
		expected = openwrt.Revision(c.ProgramUpdateTarget)
	case "node-dns":
		expected = c.nodeDNSState().Revision
	case "install", "check-update", "start", "stop", "repair", "rollback", "uninstall":
		expected = c.serviceRevision()
	default:
		return ErrInvalid
	}
	if expected != q.Revision {
		return ErrChanged
	}
	return nil
}

func validText(s string, n int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= n && strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsRune(s, utf8.RuneError)
}

// 分组与订阅共用一个出口名称空间. 手动编辑和同步导入都按同一规则校验.
func (c Config) checkOutletName(id, name string) error {
	if !validText(name, 64) || strings.TrimSpace(name) != name {
		return ErrInvalid
	}
	for _, sub := range c.Subscriptions {
		if sub.ID != id && strings.EqualFold(sub.Name, name) {
			return errors.New("代理出口名称已使用")
		}
	}
	for _, group := range c.Groups {
		if group.ID != id && strings.EqualFold(group.Name, name) {
			return errors.New("代理出口名称已使用")
		}
	}
	return nil
}

func (c Config) usesOutlet(id string) bool {
	return c.Rules.UpdateTarget == id || c.ProgramUpdateTarget == id ||
		slices.ContainsFunc(c.Devices, func(d Device) bool { return d.Target == id })
}

func (c *Config) edit(q Command) error {
	if err := c.check(q); err != nil {
		return err
	}
	q.Name = strings.TrimSpace(q.Name)
	if q.Action == "subscription" || q.Action == "group" {
		if err := c.checkOutletName(q.ID, q.Name); err != nil {
			return err
		}
	}
	switch q.Action {
	case "subscription":
		i := c.subscription(q.ID)
		s, err := c.editedSubscription(q, i)
		if err != nil {
			return err
		}
		if i >= 0 {
			c.Subscriptions[i] = s
		} else {
			if len(c.Subscriptions) >= 32 {
				return errors.New("订阅数量已达到 32 个")
			}
			s.ID = "s" + randomHex(8)
			c.Subscriptions = append(c.Subscriptions, s)
			if c.SubscriptionOrder != nil {
				c.SubscriptionOrder = append(c.SubscriptionOrder, s.ID)
			}
		}
	case "group":
		if q.Strategy != "fallback" && q.Strategy != "url-test" || q.Members == nil {
			return ErrInvalid
		}
		if err := c.checkMembers(q.Members); err != nil {
			return err
		}
		g := Group{ID: q.ID, Name: q.Name, Members: q.Members, Strategy: q.Strategy}
		if i := c.group(q.ID); i >= 0 {
			c.Groups[i] = g
		} else {
			if len(c.Groups) >= 64 {
				return errors.New("分组数量已达到 64 个")
			}
			g.ID = "g" + randomHex(8)
			c.Groups = append(c.Groups, g)
			if c.GroupOrder != nil {
				c.GroupOrder = append(c.GroupOrder, g.ID)
			}
		}
	case "subscription-order":
		if len(q.IDs) == 0 || orderedOutlets(c.Subscriptions, q.IDs) == nil {
			return ErrInvalid
		}
		c.SubscriptionOrder = slices.Clone(q.IDs)
	case "group-order":
		if len(q.IDs) == 0 || orderedOutlets(c.Groups, q.IDs) == nil {
			return ErrInvalid
		}
		c.GroupOrder = slices.Clone(q.IDs)
	case "delete":
		if c.usesOutlet(q.ID) {
			return ErrReferenced
		}
		for _, g := range c.Groups {
			for _, m := range g.Members {
				if m.Subscription == q.ID {
					return ErrReferenced
				}
			}
		}
		if i := c.subscription(q.ID); i >= 0 {
			c.Subscriptions = slices.Delete(c.Subscriptions, i, i+1)
			c.SubscriptionOrder = slices.DeleteFunc(c.SubscriptionOrder, func(id string) bool { return id == q.ID })
		} else {
			i := c.group(q.ID)
			c.Groups = slices.Delete(c.Groups, i, i+1)
			c.GroupOrder = slices.DeleteFunc(c.GroupOrder, func(id string) bool { return id == q.ID })
		}
	case "device":
		mac := openwrt.DeviceMAC(q.MAC)
		if mac == "" {
			return ErrInvalid
		}
		i := c.device(mac)
		if q.Mode == "direct" {
			if q.Target != "" {
				return ErrInvalid
			}
			if i >= 0 {
				c.Devices = slices.Delete(c.Devices, i, i+1)
			}
			return nil
		}
		if q.Mode != "smart" && q.Mode != "global" {
			return ErrInvalid
		}
		if !c.hasOutlet(q.Target) {
			return ErrChanged
		}
		d := Device{MAC: mac, Mode: q.Mode, Target: q.Target}
		if i >= 0 {
			c.Devices[i] = d
		} else {
			if len(c.Devices) >= 256 {
				return errors.New("代理设备已达到 256 台")
			}
			c.Devices = append(c.Devices, d)
		}
	case "node-dns":
		settings := q.NodeDNS()
		if !settings.Valid() {
			return ErrInvalid
		}
		c.NodeDNS = &settings
	case "rule-update-target", "program-update-target":
		if q.Target != "" && !c.hasOutlet(q.Target) {
			return ErrChanged
		}
		if q.Action == "program-update-target" {
			c.ProgramUpdateTarget = q.Target
		} else {
			c.Rules.UpdateTarget = q.Target
		}
	case "rule", "delete-rule":
		ids := c.ruleIDs()
		c.Rules.applyEntry(q)
		if q.Original != nil && q.Action == "rule" {
			ids[normalizeRule(q.Value)] = ids[q.Original.Value]
		}
		c.assignIDs(ids)
	case "rules":
		if q.Direct == nil || q.Proxy == nil || len(q.Direct)+len(q.Proxy) > maxCustomRules {
			return ErrInvalid
		}
		seen := map[string]bool{}
		for _, list := range [][]string{q.Direct, q.Proxy} {
			for i, v := range list {
				rule := normalizeRule(v)
				if rule == "" || seen[rule] {
					return errors.New("请检查重复或无效的域名, IP 和网段")
				}
				seen[rule] = true
				list[i] = rule
			}
		}
		ids := q.syncIDs
		if ids == nil {
			ids = c.ruleIDs()
		} else {
			c.Rules.Remarks = q.syncRemarks
		}
		c.Rules.Direct, c.Rules.Proxy = q.Direct, q.Proxy
		// 旧版批量保存按规范地址沿用备注, 同时清理已移除规则的备注.
		for value := range c.Rules.Remarks {
			if !seen[value] {
				delete(c.Rules.Remarks, value)
			}
		}
		c.assignIDs(ids)
	default:
		return ErrInvalid
	}
	return nil
}

// 仅接受单个域名或地址, 避免把输入中的规则分隔符拼进 Mihomo 配置.
func normalizeRule(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if p, err := netip.ParsePrefix(s); err == nil && !p.Addr().Is4In6() {
		if p.IsSingleIP() {
			return p.Addr().String()
		}
		return p.Masked().String()
	}
	if addr, err := netip.ParseAddr(s); err == nil && addr.Zone() == "" && !addr.Is4In6() {
		return addr.String()
	}
	// 域名尾点由 NormalizeHosts 统一处理, 持久化的原值可直接用于下一次条目核对.
	hosts, err := openwrt.NormalizeHosts([]openwrt.Host{{Name: s, IP: "127.0.0.1"}})
	if err != nil {
		return ""
	}
	return hosts[0].Name
}
