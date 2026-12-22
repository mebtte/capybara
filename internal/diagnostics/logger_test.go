package diagnostics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

const procd = "Sat Dec 19 06:04:33 2026 daemon.info capybara[614]: "

func TestCronBusyLog(t *testing.T) {
	// BusyBox logger 使用 user.info 标签, 事件本身按 WARN 在日志页显示.
	line := `Sat Dec 19 22:50:26 2026 user.info capybara[20529]: { "time": "2026-12-19T14:50:26+00:00", "level": "WARN", "module": "reboot", "action": "reboot.scheduled", "result": "skipped", "reason": "busy" }`
	entry, ok := parseLine([]byte(line))
	if !ok || entry.Level != "WARN" || entry.Message != "定时重启已跳过, 系统忙" {
		t.Fatal("missing scheduled reboot log", entry)
	}
}

func TestMigrationLogReasons(t *testing.T) {
	var out bytes.Buffer
	ctx := New(&out, &out).Context(t.Context())
	for _, kind := range []string{
		"procd", "boot", "directory", "program", "script", "script_content",
		"data", "occupied", "hooks", "update", "uninstall", "filesystem", "exchange",
	} {
		out.Reset()
		code := "migration_" + kind
		Warn(ctx, "service.migration", "skipped", Reason(code), slog.String("path", "/private/file"))
		entry, ok := parseLine(append([]byte(procd), out.Bytes()...))
		if !ok || entry.Reason != code || !strings.HasPrefix(entry.Message, "迁移安装目录已跳过, ") ||
			strings.Contains(out.String(), "/private/file") {
			t.Fatal(code, entry, out.String())
		}
	}
}

func TestDebugLifetime(t *testing.T) {
	var out, errs bytes.Buffer
	s := New(&out, &errs)
	now := time.Now()
	s.now = func() time.Time { return now }
	ctx := NewRequest(s.Context(t.Context()))
	Debug(ctx, "system.uci", "success")
	if out.Len() != 0 {
		t.Fatal("debug enabled by default")
	}
	s.SetDebug(nil, true)
	_, until := s.Status()
	if until == nil || until.Sub(now) != 30*time.Minute {
		t.Fatal("invalid expiration")
	}
	now = now.Add(30*time.Minute - time.Second)
	Debug(ctx, "system.uci", "success", slog.Int("durationMs", 0))
	now = now.Add(time.Second)
	Debug(ctx, "system.uci", "failed")
	_, until = s.Status()
	if until != nil || bytes.Count(out.Bytes(), []byte("\n")) != 1 {
		t.Fatal("debug did not expire on time")
	}
	_, until, _ = s.SetDebug(nil, true)
	s.SetDebug(until, false)
	if s.Level() != slog.LevelInfo {
		t.Fatal("manual debug stop failed")
	}
	Error(ctx, "wifi.reload", "failed", Reason("timeout"), slog.Int("exitCode", 1))
	event, ok := parseLine(append([]byte(procd), errs.Bytes()...))
	if !ok || event.Level != "ERROR" || event.RequestID != RequestID(ctx) || event.ExitCode == nil || *event.ExitCode != 1 || !strings.Contains(event.Message, "超时") {
		t.Fatalf("error stream: %+v", event)
	}
}

func TestDebugChanges(t *testing.T) {
	var out bytes.Buffer
	s := New(&out, &out)
	now := time.Now()
	s.now = func() time.Time { return now }
	change := func(expected *time.Time, enabled, success bool, want *time.Time) {
		t.Helper()
		stamp, until, ok := s.SetDebug(expected, enabled)
		if !stamp.Equal(now) || ok != success || (until == nil) != (want == nil) || want != nil && !until.Equal(*want) {
			t.Fatalf("debug=%t, expected=%v, ok=%t, until=%v, want=%v", enabled, expected, ok, until, want)
		}
	}
	first := now.Add(DebugDuration).UTC()
	change(nil, true, true, &first)
	now = now.Add(time.Minute)
	change(nil, true, true, &first)
	change(nil, false, false, &first)
	change(&first, false, true, nil)
	change(&first, false, true, nil)
	change(&first, true, false, nil)
	// 原页面仍显示第一个时段. 相差一纳秒的截止时间也属于新时段.
	now = now.Add(-time.Minute + time.Nanosecond)
	second := now.Add(DebugDuration).UTC()
	change(nil, true, true, &second)
	change(&first, false, false, &second)
	now = now.Add(DebugDuration)
	change(&second, false, true, nil)
	third := now.Add(DebugDuration).UTC()
	change(&second, true, true, &third)
	change(&second, false, false, &third)
}

func TestLogWhitelist(t *testing.T) {
	var out bytes.Buffer
	s := New(&out, &out)
	s.SetDebug(nil, true)
	ctx := NewRequest(s.Context(t.Context()))
	Debug(ctx, "private-action", "success")
	Info(ctx, "wifi.edit", "private-value")
	Info(ctx, "wifi.edit", "success", slog.String("password", "private-key"), slog.String("requestId", "private-id"),
		Reason("private-body"), slog.String("version", "private-tag"), slog.Any("status", "private-archive"), slog.String("ssid", "private-ssid"))
	if strings.Contains(out.String(), "private") || bytes.Count(out.Bytes(), []byte("\n")) != 1 {
		t.Fatal("unapproved data written")
	}
	event, ok := parseLine(append([]byte(procd), out.Bytes()...))
	if !ok || event.Action != "wifi.edit" || event.RequestID != RequestID(ctx) {
		t.Fatal("cannot read structured record")
	}
	// 日志来自系统共享缓冲, 读取时同样忽略非服务文本和伪造的自由格式字段.
	line := procd + `{"time":"2026-12-19T06:00:00Z","level":"WARN","action":"auth.login","module":"auth","result":"rejected","message":"private","msg":"private","reason":"private","requestId":"private","version":"private","cookie":"private"}`
	event, ok = parseLine([]byte(line))
	raw, _ := json.Marshal(event)
	if !ok || bytes.Contains(raw, []byte("private")) || event.Message != "登录被拒绝" {
		t.Fatal("untrusted system log field included")
	}
	for _, bad := range []string{"other app " + line, strings.Replace(line, "capybara[", "other[", 1), line + "{}", procd + "not json", strings.Replace(line, "auth.login", "other.command", 1), strings.Replace(line, "WARN", "private", 1)} {
		if _, ok := parseLine([]byte(bad)); ok {
			t.Fatal("accepted unrelated or malformed event")
		}
	}
}

func TestRecentBoundAndOrder(t *testing.T) {
	var data strings.Builder
	for i := 0; i < 254; i++ {
		fmt.Fprintf(&data, "%s{\"time\":\"2026-12-19T06:00:00Z\",\"level\":\"INFO\",\"module\":\"service\",\"action\":\"service.start\",\"result\":\"success\",\"count\":%d}\n", procd, i)
		data.WriteString("unrelated system message\n")
	}
	data.WriteString(strings.Repeat("x", 8000) + "\n")
	data.WriteString(procd + `{"time":"2026-12-19T06:01:00Z","level":"INFO","module":"service","action":"service.start","version":"1.2.3","result":"success"}`)
	got, err := recent(strings.NewReader(data.String()))
	if err != nil || len(got) != 200 || got[0].Version != "1.2.3" || got[1].Count != 253 || got[199].Count != 55 {
		t.Fatal("unexpected recent log selection")
	}
	empty, err := recent(strings.NewReader(""))
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatal("empty result must be an array")
	}
}
