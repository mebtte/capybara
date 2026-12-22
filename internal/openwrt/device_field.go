package openwrt

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// DHCP host 的名称和固定地址共享提交/重载流程. 每个字段独立核对旧值并保存恢复记录.
type deviceRecord[R any] interface {
	comparable
	valid() bool
	canSet(R) bool
}

type deviceField[R deviceRecord[R]] struct {
	client                                           *Client
	path, code, action                               string
	changed, conflict, unsupported, pending, blocked error
}

type deviceChange[R deviceRecord[R]] struct {
	MAC    string `json:"mac"`
	Before R      `json:"expected"`
	After  R      `json:"next"`
}

func (f deviceField[R]) uci(ctx context.Context, input any) (R, error) {
	var zero R
	var result struct {
		State  string `json:"state"`
		Record *R     `json:"record"`
	}
	if err := f.client.runUCIScript(ctx, f.code, input, &result); err != nil {
		return zero, err
	}
	switch result.State {
	case "pending":
		return zero, ErrHostsPending
	case "conflict":
		return zero, f.conflict
	case "unsupported":
		return zero, f.unsupported
	case "ok", "changed":
		if result.Record != nil && (*result.Record).valid() {
			if result.State == "changed" {
				return *result.Record, f.changed
			}
			return *result.Record, nil
		}
	}
	return zero, errResponse
}

func (f deviceField[R]) read(ctx context.Context, mac string) (R, error) {
	return f.uci(ctx, map[string]string{"mac": mac})
}

// 进程超时可能发生在 commit 之后. 正向提交和回滚都只尝试一次, 用正式配置判定结果.
func (f deviceField[R]) commit(ctx context.Context, change deviceChange[R]) (R, error) {
	current, err := f.uci(ctx, change)
	if err == nil && current != change.After {
		err = errResponse
	}
	if !errors.Is(err, errUnavailable) && !errors.Is(err, errResponse) {
		return current, err
	}
	current, readErr := f.read(ctx, change.MAC)
	switch {
	case readErr != nil:
		return current, f.pending
	case current == change.Before:
		return current, err
	case current == change.After:
		return current, nil
	default:
		return current, f.changed
	}
}

func (f deviceField[R]) reload(ctx context.Context, mac string, want R) (R, error) {
	var zero R
	reload, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := f.client.reloadDNSMasq(reload); err != nil {
		return zero, errUnavailable
	}
	current, err := f.read(ctx, mac)
	if err == nil && current != want {
		err = f.changed
	}
	if err != nil && !errors.Is(err, f.changed) && !errors.Is(err, f.unsupported) {
		err = f.pending
	}
	return current, err
}

// 保存和后台恢复前确认 dnsmasq 已在运行, 避免重载时启动管理员停用的服务.
func (c *Client) dnsmasqRunning(ctx context.Context) bool {
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return c.run(exec.CommandContext(check, dnsmasqService, "running")) == nil
}

func (f deviceField[R]) apply(ctx context.Context, change deviceChange[R]) (R, error) {
	var zero R
	if !f.client.dnsmasqRunning(ctx) {
		return zero, errUnavailable
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := f.begin(change); err != nil {
		return zero, err
	}
	// 浏览器断开后仍然完成应用或回滚, 每个外部命令有独立时限.
	ctx = context.WithoutCancel(ctx)
	current, err := f.commit(ctx, change)
	if err == nil {
		current, err = f.reload(ctx, change.MAC, change.After)
		if errors.Is(err, errUnavailable) {
			// DNS 服务应用失败时只撤销仍匹配目标值的字段, 保护同时发生的外部编辑.
			current, err = f.rollback(ctx, change)
		}
	}
	if !errors.Is(err, f.pending) {
		if finishErr := f.finish(change); finishErr != nil {
			return current, finishErr
		}
	}
	return current, err
}

func (f deviceField[R]) rollback(ctx context.Context, change deviceChange[R]) (R, error) {
	current, err := f.commit(ctx, deviceChange[R]{change.MAC, change.After, change.Before})
	if err == nil {
		current, err = f.reload(ctx, change.MAC, change.Before)
	}
	switch {
	case err == nil:
		return current, errUnavailable
	case errors.Is(err, f.changed), errors.Is(err, f.unsupported):
		return current, err
	default:
		return current, f.pending
	}
}
