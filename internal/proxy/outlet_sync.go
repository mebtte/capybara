package proxy

import "strings"

// SyncOutlets 只包含用户配置的出口和标签顺序. URL 含私有凭据, 仅用于同步文件和本机快照.
type SyncOutlets struct {
	Subscriptions []SyncSubscription `json:"subscriptions"`
	Groups        []SyncGroup        `json:"groups"`
}

type SyncSubscription struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	AutoUpdate  bool   `json:"autoUpdate"`
	UpdateHours int    `json:"updateHours"`
}

type SyncGroup struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Strategy string   `json:"strategy"`
	Members  []Member `json:"members"`
}

func (s Subscription) syncSubscription() SyncSubscription {
	return SyncSubscription{s.ID, s.Name, s.URL, s.AutoUpdate, s.hours()}
}

func (c Config) syncOutlets() SyncOutlets {
	out := SyncOutlets{
		Subscriptions: make([]SyncSubscription, len(c.Subscriptions)),
		Groups:        make([]SyncGroup, len(c.Groups)),
	}
	for i, s := range orderedOutlets(c.Subscriptions, outletIDs(c.Subscriptions, c.SubscriptionOrder)) {
		out.Subscriptions[i] = s.syncSubscription()
	}
	for i, g := range orderedOutlets(c.Groups, outletIDs(c.Groups, c.GroupOrder)) {
		out.Groups[i] = SyncGroup{g.ID, g.Name, g.Strategy, g.Members}
	}
	return out
}

// ReadOutlets 区分整个配置文件缺失和明确保存的空列表.
func (m *Manager) ReadOutlets() (SyncOutlets, error) {
	c, err := m.readSyncConfig()
	if err != nil || c == nil {
		return SyncOutlets{}, err
	}
	rows := c.syncOutlets()
	return rows, ValidateSyncOutlets(rows)
}

func ValidateSyncOutlets(rows SyncOutlets) error {
	_, err := rows.config()
	return err
}

// 先按目标集合建立全部订阅, 再按稳定 ID 校验每组成员, 允许同一批次新增或移除引用.
func (rows SyncOutlets) config() (Config, error) {
	if rows.Subscriptions == nil || len(rows.Subscriptions) > 32 || rows.Groups == nil || len(rows.Groups) > 64 {
		return Config{}, ErrInvalid
	}
	var c Config
	for _, s := range rows.Subscriptions {
		if !ValidOutletID(s.ID) || s.ID[0] != 's' || c.hasOutlet(s.ID) || c.checkOutletName(s.ID, s.Name) != nil ||
			!validUpdateHours(s.UpdateHours) || s.AutoUpdate != (s.UpdateHours > 0) || strings.TrimSpace(s.URL) != s.URL {
			return Config{}, ErrInvalid
		}
		if _, err := parseSubscriptionURL(s.URL); err != nil {
			return Config{}, ErrInvalid
		}
		c.Subscriptions = append(c.Subscriptions, Subscription{
			ID: s.ID, Name: s.Name, URL: s.URL, AutoUpdate: s.AutoUpdate, UpdateHours: s.UpdateHours,
		})
	}
	for _, g := range rows.Groups {
		if !ValidOutletID(g.ID) || g.ID[0] != 'g' || c.hasOutlet(g.ID) || c.checkOutletName(g.ID, g.Name) != nil ||
			g.Strategy != "url-test" && g.Strategy != "fallback" || g.Members == nil || c.checkMembers(g.Members) != nil {
			return Config{}, ErrInvalid
		}
		c.Groups = append(c.Groups, Group{ID: g.ID, Name: g.Name, Strategy: g.Strategy, Members: g.Members})
	}
	return c, nil
}
