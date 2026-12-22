package proxy

import (
	"errors"
	"slices"
	"strings"

	"capybara/internal/openwrt"
)

const maxCustomRules = 512

// RuleEntry 保存弹窗打开时的规范地址, 分流方式和备注, 允许其它规则独立调整.
type RuleEntry struct {
	Mode   string `json:"mode"`
	Value  string `json:"value"`
	Remark string `json:"remark,omitempty"`
}

func validRuleRemark(s string) bool {
	return s == "" || strings.TrimSpace(s) == s && validText(s, 128)
}

func (r *Rules) entries(mode string) *[]string {
	switch mode {
	case "direct":
		return &r.Direct
	case "proxy":
		return &r.Proxy
	}
	return nil
}

func (r Rules) checkEntry(q Command) error {
	if !openwrt.ValidRevision(q.Revision) {
		return ErrInvalid
	}
	old := q.Original
	if old != nil {
		list := r.entries(old.Mode)
		if list == nil || old.Value == "" || normalizeRule(old.Value) != old.Value || !validRuleRemark(old.Remark) {
			return ErrInvalid
		}
		if !slices.Contains(*list, old.Value) || r.Remarks[old.Value] != old.Remark {
			return ErrChanged
		}
	}
	if q.Action == "delete-rule" {
		if old == nil || q.Value != "" || q.Mode != "" || q.Remark != nil {
			return ErrInvalid
		}
		return nil
	}
	value := normalizeRule(q.Value)
	if r.entries(q.Mode) == nil || value == "" {
		return errors.New("请填写一个有效的域名, IP 或 CIDR 网段")
	}
	if q.Remark != nil && !validRuleRemark(strings.TrimSpace(*q.Remark)) {
		return errors.New("备注最多 128 个字符, 请使用单行文本")
	}
	// 仅在目标地址被占用或额度用尽时核对列表版本, 并发冲突由界面重读后确认.
	if (old == nil || value != old.Value) && (slices.Contains(r.Direct, value) || slices.Contains(r.Proxy, value)) {
		if r.customRevision() != q.Revision {
			return ErrChanged
		}
		return errors.New("同一个地址只能设置一条规则")
	}
	if old == nil && len(r.Direct)+len(r.Proxy) >= maxCustomRules {
		if r.customRevision() != q.Revision {
			return ErrChanged
		}
		return errors.New("直连和代理规则合计最多 512 条")
	}
	return nil
}

// 在写锁内用已核对的原值重新定位. 同类替换保留顺序, 跨类移动追加到新列表末尾.
func (r *Rules) applyEntry(q Command) {
	value := normalizeRule(q.Value)
	// 省略备注时沿用已核对的原值, 显式提交空字符串时清除.
	remark := ""
	if old := q.Original; old != nil {
		remark = old.Remark
		delete(r.Remarks, old.Value)
	}
	if q.Remark != nil {
		remark = strings.TrimSpace(*q.Remark)
	}
	if q.Action == "rule" && remark != "" {
		if r.Remarks == nil {
			r.Remarks = make(map[string]string)
		}
		r.Remarks[value] = remark
	}
	if old := q.Original; old != nil {
		list := r.entries(old.Mode)
		i := slices.Index(*list, old.Value)
		if old.Mode == q.Mode {
			(*list)[i] = value
			return
		}
		*list = slices.Delete(*list, i, i+1)
	}
	if q.Action == "rule" {
		list := r.entries(q.Mode)
		*list = append(*list, value)
	}
}
