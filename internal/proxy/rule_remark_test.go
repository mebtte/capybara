package proxy

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
)

func TestRuleRemarkEditAndConflict(t *testing.T) {
	m := installedKernel(t, firstKernel)
	submit(t, m, Command{Action: "rules", Revision: Rules{}.customRevision(),
		Direct: []string{"a.example", "b.example"}, Proxy: []string{}})
	before := snapshotState(t, m).Rules
	template, err := readFile(m.path(templateFile))
	if err != nil {
		t.Fatal(err)
	}
	m.apply = func(context.Context, Config, bool) error {
		t.Fatal("修改备注触发了 Mihomo 重载")
		return nil
	}
	// 旧配置的原值为空. 两端同时编辑不同条目时各自提交.
	remark := "  办公网络  "
	edit := Command{Action: "rule", Revision: before.Revision, Mode: "direct", Value: " A.EXAMPLE. ", Remark: &remark,
		Original: &RuleEntry{Mode: "direct", Value: "a.example"}}
	submit(t, m, edit)
	current := snapshotState(t, m).Rules
	if current.Revision == before.Revision || current.UpdateRevision != before.UpdateRevision || current.Remarks["a.example"] != "办公网络" {
		t.Fatal(current)
	}
	for _, stale := range []Command{
		edit,
		{Action: "delete-rule", Revision: before.Revision, Original: edit.Original},
		{Action: "rules", Revision: before.Revision, Direct: before.Direct, Proxy: before.Proxy},
	} {
		if !errors.Is(m.Check(stale), ErrChanged) || !errors.Is(m.Execute(t.Context(), stale, nil, nil), ErrChanged) {
			t.Fatal("接受过期备注", stale)
		}
	}
	other := strings.Repeat("🌏", 128)
	submit(t, m, Command{Action: "rule", Revision: before.Revision, Mode: "direct", Value: "b.example", Remark: &other,
		Original: &RuleEntry{Mode: "direct", Value: "b.example"}})
	// 重新确认后可清除备注, 保留另一端并发更新的其它备注.
	edit.Revision, edit.Original.Remark, remark = current.Revision, "办公网络", "  "
	submit(t, m, edit)
	c, _, err := m.load()
	if err != nil || !maps.Equal(c.Rules.Remarks, map[string]string{"b.example": other}) {
		t.Fatal(c.Rules.Remarks, err)
	}
	got, err := buildConfig(c)
	if err != nil || !bytes.Equal(got, template) {
		t.Fatal("备注影响了 Mihomo 配置", err)
	}
}

func TestRuleRemarkMoveAndDelete(t *testing.T) {
	m := isolated(t)
	remark := "内网"
	submit(t, m, Command{Action: "rule", Revision: Rules{}.customRevision(), Mode: "direct", Value: "192.0.2.4/24", Remark: &remark})
	before := snapshotState(t, m).Rules
	if before.Remarks["192.0.2.0/24"] != remark {
		t.Fatal(before)
	}
	submit(t, m, Command{Action: "rule", Revision: before.Revision, Mode: "proxy", Value: " WORK.EXAMPLE. ",
		Original: &RuleEntry{Mode: "direct", Value: "192.0.2.0/24", Remark: remark}})
	other := "测试地址"
	submit(t, m, Command{Action: "rule", Revision: before.Revision, Mode: "direct", Value: "test.example", Remark: &other})
	now := snapshotState(t, m).Rules
	if !maps.Equal(now.Remarks, map[string]string{"work.example": remark, "test.example": other}) {
		t.Fatal(now)
	}
	submit(t, m, Command{Action: "rules", Revision: now.Revision, Direct: []string{"WORK.EXAMPLE"}, Proxy: []string{}})
	now = snapshotState(t, m).Rules
	if !maps.Equal(now.Remarks, map[string]string{"work.example": remark}) {
		t.Fatal(now)
	}
	submit(t, m, Command{Action: "delete-rule", Revision: now.Revision, Original: &RuleEntry{Mode: "direct", Value: "work.example", Remark: remark}})
	if got := snapshotState(t, m).Rules; len(got.Remarks) != 0 {
		t.Fatal(got)
	}
}

func TestRuleRemarkValidation(t *testing.T) {
	c := Config{Secret: randomHex(32), Rules: Rules{Direct: []string{"a.example"}}}
	rev := c.Rules.customRevision()
	for _, invalid := range []string{strings.Repeat("字", 129), "换\n行", "空\x00字符"} {
		q := Command{Action: "rule", Revision: rev, Mode: "proxy", Value: "b.example", Remark: &invalid}
		if c.edit(q) == nil || c.Rules.customRevision() != rev {
			t.Fatal(invalid)
		}
	}
	for _, invalid := range []map[string]string{{"a.example": ""}, {"a.example": "空格 "}, {"b.example": "已删除"}} {
		c.Rules.Remarks = invalid
		img, err := render(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(img.Settings); !errors.Is(err, ErrConflict) {
			t.Fatal(invalid, err)
		}
	}
}
