package proxy

import (
	"context"
	"os"
	"regexp"

	"capybara/internal/openwrt"
)

// SyncRule 是可交换的全部字段. 设备、出口和订阅保留在本机.
type SyncRule struct {
	ID string `json:"id"`
	RuleEntry
}

var syncID = regexp.MustCompile("^[0-9a-f]{8,32}$")

func ValidateSyncRules(rows []SyncRule) error {
	if rows == nil || len(rows) > maxCustomRules {
		return ErrInvalid
	}
	values, ids := map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		if !validRuleRemark(row.Remark) || !syncID.MatchString(row.ID) || ids[row.ID] || row.Mode != "direct" && row.Mode != "proxy" ||
			row.Value == "" || normalizeRule(row.Value) != row.Value || values[row.Value] {
			return ErrInvalid
		}
		values[row.Value], ids[row.ID] = true, true
	}
	return nil
}

func (c Config) syncRules() []SyncRule {
	rows := make([]SyncRule, 0, len(c.Rules.Direct)+len(c.Rules.Proxy))
	for _, mode := range []string{"direct", "proxy"} {
		for _, v := range *c.Rules.entries(mode) {
			id := c.RuleIDs[v]
			if id == "" {
				// 旧配置在首次编辑前也需要可重复读取的 ID.
				id = openwrt.Revision(v)
			}
			rows = append(rows, SyncRule{id, RuleEntry{Mode: mode, Value: v, Remark: c.Rules.Remarks[v]}})
		}
	}
	return rows
}

func (c Config) ruleIDs() map[string]string {
	ids := map[string]string{}
	for _, row := range c.syncRules() {
		ids[row.Value] = row.ID
	}
	return ids
}

// 变更地址和切换模式沿用 ID, 删除后重新添加视为新规则.
func (c *Config) assignIDs(previous map[string]string) {
	c.RuleIDs = map[string]string{}
	for _, list := range [][]string{c.Rules.Direct, c.Rules.Proxy} {
		for _, v := range list {
			id := previous[v]
			if id == "" {
				id = randomHex(16)
			}
			c.RuleIDs[v] = id
		}
	}
}

func (m *Manager) ReadRules() ([]SyncRule, error) {
	// 持锁读取已确认配置, 避免把即将回滚的中间版本上传.
	if _, err := os.Lstat(m.root); os.IsNotExist(err) {
		return nil, nil
	}
	release, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer release()
	c, data, err := m.load()
	if err != nil {
		return nil, err
	}
	if m.Pending() {
		return nil, ErrBusy
	}
	if data == nil {
		return nil, nil
	}
	rows := c.syncRules()
	return rows, ValidateSyncRules(rows)
}

// 在代理原有事务内同时提交规则和身份映射. 只核对自定义规则, 保留其它配置变化.
func (m *Manager) ApplyRules(ctx context.Context, revision string, rows []SyncRule) error {
	if err := ValidateSyncRules(rows); err != nil {
		return err
	}
	q := Command{Action: "rules", Revision: revision, Direct: []string{}, Proxy: []string{}, syncIDs: map[string]string{}, syncRemarks: map[string]string{}}
	for _, row := range rows {
		q.syncIDs[row.Value] = row.ID
		if row.Remark != "" {
			q.syncRemarks[row.Value] = row.Remark
		}
		if row.Mode == "direct" {
			q.Direct = append(q.Direct, row.Value)
		} else {
			q.Proxy = append(q.Proxy, row.Value)
		}
	}
	return m.Execute(ctx, q, nil, nil)
}
