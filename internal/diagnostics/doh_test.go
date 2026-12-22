package diagnostics

import (
	"strings"
	"testing"
)

func TestDoHMonitorLog(t *testing.T) {
	const header = "Sat Dec 19 22:50:26 2026 user.info capybara[20529]: "
	// 独立监控复用定时任务日志格式. 从允许的动作和结果生成界面文案.
	for _, tc := range []struct{ level, action, result, message string }{
		{"WARN", "dns.fallback", "success", "回退到系统 DNS 成功"},
		{"ERROR", "dns.upstream", "failed", "加密 DNS 解析失败"},
		{"INFO", "dns.upstream", "recovered", "加密 DNS 解析已恢复"},
	} {
		line := header + `{"time":"2026-12-19T14:50:26+00:00","level":"` + tc.level + `","module":"dns","action":"` + tc.action + `","result":"` + tc.result + `","message":"private-host"}`
		entry, ok := parseLine([]byte(line))
		if !ok || entry.Level != tc.level || entry.Module != "dns" || entry.Message != tc.message {
			t.Fatal(entry)
		}
		if _, ok := parseLine([]byte(strings.Replace(line, tc.action, "dns.private", 1))); ok {
			t.Fatal("接受了未知的 DNS 动作")
		}
	}
}
