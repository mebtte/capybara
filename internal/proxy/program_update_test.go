package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestProgramUpdateTarget(t *testing.T) {
	m := isolated(t)
	if u, err := m.ProgramUpdateProxy(t.Context(), ""); err != nil || u != nil {
		t.Fatal("首次使用应直连", err)
	}
	if _, err := m.ProgramUpdateProxy(t.Context(), "s0123456789abcdef"); err != ErrChanged {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.root); !os.IsNotExist(err) {
		t.Fatal("读取出口创建了代理目录")
	}
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	submit(t, m, Command{Action: "group", Name: "分组", Strategy: "fallback", Members: []Member{}})
	before := snapshotState(t, m)
	sub, group := before.Subscriptions[0], before.Groups[0]
	if before.ProgramUpdateTarget != "" || before.ProgramUpdateRevision == "" || !ValidOutletID(sub.ID) || !ValidOutletID(group.ID) {
		t.Fatal(before)
	}
	cmd := Command{Action: "program-update-target", Revision: before.ProgramUpdateRevision, Target: sub.ID}
	submit(t, m, cmd)
	// 分流规则与程序更新独立保存. 同一设置的过期修改需要重新确认.
	submit(t, m, Command{Action: "rule-update-target", Revision: before.Rules.UpdateRevision, Target: group.ID})
	cmd.Target = group.ID
	if m.Check(cmd) != ErrChanged || m.Execute(t.Context(), cmd, nil, nil) != ErrChanged {
		t.Fatal("接受过期的更新出口")
	}
	state := snapshotState(t, m)
	if state.ProgramUpdateTarget != sub.ID || state.Rules.UpdateTarget != group.ID {
		t.Fatal(state)
	}
	checkDelete := func(id, revision string) {
		t.Helper()
		err := m.Execute(t.Context(), Command{Action: "delete", ID: id, Revision: revision}, nil, nil)
		if err != ErrReferenced {
			t.Fatal("应保护更新出口", err)
		}
	}
	checkDelete(sub.ID, sub.Revision)
	cmd.Revision = state.ProgramUpdateRevision
	submit(t, m, Command{Action: "rule-update-target", Revision: state.Rules.UpdateRevision})
	submit(t, m, cmd)
	checkDelete(group.ID, group.Revision)
	submit(t, m, Command{Action: "delete", ID: sub.ID, Revision: sub.Revision})
	state = snapshotState(t, m)
	if state.ProgramUpdateTarget != group.ID || state.Rules.UpdateTarget != "" {
		t.Fatal(state)
	}
	for _, id := range []string{sub.ID, "DIRECT", "http://proxy.example", "src-" + group.ID} {
		cmd := Command{Action: "program-update-target", Revision: state.ProgramUpdateRevision, Target: id}
		if m.Execute(t.Context(), cmd, nil, nil) != ErrChanged || (id != sub.ID && ValidOutletID(id)) {
			t.Fatal("接受无效出口", id)
		}
	}
	submit(t, m, Command{Action: "program-update-target", Revision: state.ProgramUpdateRevision})
	submit(t, m, Command{Action: "delete", ID: group.ID, Revision: group.Revision})
}

func TestProgramUpdateProxy(t *testing.T) {
	m := installedKernel(t, firstKernel)
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	before := snapshotState(t, m)
	id := before.Subscriptions[0].ID
	edit := Command{Action: "program-update-target", Revision: before.ProgramUpdateRevision, Target: id}
	submit(t, m, edit)
	reject := func(expected string, want error) {
		t.Helper()
		if u, err := m.ProgramUpdateProxy(t.Context(), expected); u != nil || !errors.Is(err, want) {
			t.Fatalf("错误出口 %q, got %v want %v", expected, err, want)
		}
	}
	reject("", ErrChanged)
	reject(id, ErrOffline)
	if m.Check(Command{Action: "uninstall", Revision: before.Service.Revision}) != ErrChanged {
		t.Fatal("过期卸载清除了新选出口")
	}
	submit(t, m, Command{Action: "start", Revision: snapshotState(t, m).Service.Revision})
	c := assertKernel(t, m, firstKernel, "", true)
	u, err := m.ProgramUpdateProxy(t.Context(), id)
	if err != nil || u == nil || u.Hostname() != "127.0.0.1" || u.String() != programProxyURL(c).String() {
		t.Fatal("本机出口错误", err)
	}
	m.ready = func(context.Context, Config) bool { return false }
	reject(id, ErrOffline)
	m.ready = func(context.Context, Config) bool { return true }
	m.check = func(Config, bool) error { return ErrConflict }
	reject(id, ErrConflict)
	m.check = func(Config, bool) error { return nil }
	submit(t, m, Command{Action: "stop", Revision: c.serviceRevision()})
	reject(id, ErrOffline)
	stopped := snapshotState(t, m)
	submit(t, m, Command{Action: "program-update-target", Revision: stopped.ProgramUpdateRevision})
	if u, err := m.ProgramUpdateProxy(t.Context(), ""); err != nil || u != nil {
		t.Fatal("停用后切回直连", err)
	}
	submit(t, m, edit)
	submit(t, m, Command{Action: "uninstall", Revision: snapshotState(t, m).Service.Revision})
	if u, err := m.ProgramUpdateProxy(t.Context(), ""); err != nil || u != nil {
		t.Fatal("卸载后恢复直连", err)
	}
	submit(t, m, Command{Action: "delete", ID: id, Revision: before.Subscriptions[0].Revision})
}

func TestProgramUpdateTargetRecovery(t *testing.T) {
	m, _ := interruptedEdit(t)
	submit(t, m, Command{Action: "subscription", Name: "订阅", URL: "https://example.org/list"})
	before := snapshotState(t, m)
	id := before.Subscriptions[0].ID
	submit(t, m, Command{Action: "program-update-target", Revision: before.ProgramUpdateRevision, Target: id})
	// 切回直连时应用与回滚连续失败, 恢复完成前保护上一次保存的出口.
	cmd := Command{Action: "program-update-target", Revision: snapshotState(t, m).ProgramUpdateRevision}
	m.apply = func(ctx context.Context, _ Config, _ bool) error {
		if _, err := m.ProgramUpdateProxy(ctx, id); err != ErrBusy {
			t.Fatal("更新访问了变更中的配置", err)
		}
		return errStartup
	}
	if err := m.Execute(t.Context(), cmd, nil, nil); err != errStartup || !m.Pending() {
		t.Fatal(err)
	}
	for _, target := range []string{id, ""} {
		if u, err := m.ProgramUpdateProxy(t.Context(), target); err != ErrBusy || u != nil {
			t.Fatal("待恢复时使用了未确认的出口", err)
		}
	}
	m.apply = func(context.Context, Config, bool) error { return nil }
	for range 2 {
		if err := m.Recover(t.Context()); err != nil || m.Pending() {
			t.Fatal(err)
		}
	}
	c, _, err := m.load()
	if err != nil || c.ProgramUpdateTarget != id {
		t.Fatal("出口恢复失败", err)
	}
	c.Subscriptions = nil
	data, _ := json.Marshal(c)
	if _, err := loadConfig(data); err != ErrConflict {
		t.Fatal("应识别丢失的出口", err)
	}
	submit(t, m, cmd)
}
