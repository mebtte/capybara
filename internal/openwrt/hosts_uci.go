package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"time"
)

type hostsUpdate struct {
	Previous []Host `json:"previous"`
	Next     []Host `json:"next"`
}

func (c *Client) Hosts(ctx context.Context) ([]Host, error) {
	// 同步快照在写入确认或回滚完成后读取, 避免将中间状态上传到远端.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	unlock, err := c.lockDeviceDHCP(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return c.readHosts(ctx, hostsReadCode)
}

func (c *Client) readHosts(ctx context.Context, script string) ([]Host, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var data statusBuffer
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", script)
	cmd.Stdout = &data
	if c.runUCICommand(ctx, cmd) != nil {
		return nil, errUnavailable
	}
	if string(data) == "pending" {
		return nil, ErrHostsPending
	}
	var hosts []Host
	if json.Unmarshal(data, &hosts) != nil {
		return nil, errResponse
	}
	if _, err := NormalizeHosts(hosts); err != nil {
		return nil, errResponse
	}
	return hosts, nil
}

func (c *Client) SetHosts(ctx context.Context, revision string, hosts []Host) error {
	if !ValidRevision(revision) {
		return ErrInvalidHosts
	}
	next, err := NormalizeHosts(hosts)
	if err != nil {
		return err
	}
	// 与 WiFi 共用写锁. 限制排队和初始读取时间, 为提交后的核对和回滚留出时间.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	unlock, err := c.lockDeviceDHCP(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	previous, err := c.readHosts(ctx, hostsCheckedReadCode)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 旧版本重试时, 上次请求可能只写入了 UCI. 只补做重载和核对.
	if slices.Equal(previous, next) {
		if revision != HostsRevision(previous) {
			return c.reloadHosts(context.WithoutCancel(ctx), next)
		}
		return nil
	}
	if revision != HostsRevision(previous) {
		return ErrHostsChanged
	}
	// 提交后即使浏览器断开也完成重载, 各命令使用独立超时.
	return c.applyHosts(context.WithoutCancel(ctx), previous, next)
}

func (c *Client) writeHosts(ctx context.Context, prev, next []Host) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	data, err := json.Marshal(hostsUpdate{Previous: prev, Next: next})
	if err != nil {
		return errResponse
	}
	var result statusBuffer
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", hostsWriteCode)
	cmd.Stdin, cmd.Stdout = bytes.NewReader(data), &result
	if c.runUCICommand(ctx, cmd) != nil {
		return errUnavailable
	}
	switch string(result) {
	case "ok":
		return nil
	case "conflict":
		return ErrHostConflict
	case "stale":
		return ErrHostsChanged
	case "pending":
		return ErrHostsPending
	default:
		return errResponse
	}
}
