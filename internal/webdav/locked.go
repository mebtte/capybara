package webdav

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var (
	validOwner   = regexp.MustCompile("^[0-9a-f]{32}$")
	errWriteLock = errors.New("WebDAV 同步文件正在写入, 请稍后重试")
)

// Resource 将文件名限制在已知资源集合中, 写锁和数据使用同一份名称.
type Resource uint8

const (
	ProxyRules Resource = iota
	Hosts
	Subscriptions
	Tasks
	ProxyOutlets
	ResourceCount
)

func (r Resource) file() string {
	switch r {
	case ProxyOutlets:
		return "proxy-outlets.json"
	case Tasks:
		return "tasks.json"
	case Hosts:
		return hostsFile
	case Subscriptions:
		return "dns-subscriptions.json"
	default:
		return rulesFile
	}
}
func (c Config) ReadResource(ctx context.Context, resource Resource) ([]byte, string, error) {
	return c.get(ctx, resource.file())
}
func (c Config) WriteResource(ctx context.Context, resource Resource, data []byte, etag string) error {
	return c.put(ctx, resource.file(), data, etag)
}

// 同一秒内的等长修改可能共用 ETag. 锁模式用文件内容同时校验冲突确认和写入.
func contentVersion(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (c Config) ReadLocked(ctx context.Context, resource Resource) ([]byte, string, error) {
	data, _, err := c.get(ctx, resource.file())
	if err != nil {
		return nil, "", err
	}
	return data, contentVersion(data), nil
}

// LockMethod 的零值表示直接使用条件 PUT. 两种锁方式共用同一目标文件.
type LockMethod string

const (
	LockMove LockMethod = "MOVE"
	LockCopy LockMethod = "COPY"
)

func (m LockMethod) Valid() bool {
	return m == LockMove || m == LockCopy
}

// 部分网盘 COPY 到空位置也返回 204. MOVE 的 204 可能表示已覆盖其他写入方.
func (m LockMethod) created(code int) bool {
	return code == http.StatusCreated || m == LockCopy && code == http.StatusNoContent
}

// 源和目标都是同一目录下的内部文件名. 探测和写入始终使用相同的独占创建请求.
func (c Config) placeLock(ctx context.Context, method LockMethod, src, dst string) (int, error) {
	req, err := c.newRequest(ctx, string(method), src, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Destination", strings.TrimSuffix(req.URL.String(), src)+dst)
	req.Header.Set("Overwrite", "F")
	resp, err := doRequest(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return 0, errTimeout
		}
		return 0, errNetwork
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

func (c Config) deleteFile(ctx context.Context, name string) error {
	resp, err := c.request(ctx, http.MethodDelete, name, nil, "")
	if err == ErrMissing {
		return nil
	}
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (m LockMethod) prefix(resource Resource) string {
	if m == LockCopy {
		return "capybara-write-" + resource.file() + "-"
	}
	return "capybara-write-"
}

func (m LockMethod) markers(resource Resource, owner string) (string, string, []byte) {
	return m.prefix(resource) + owner + ".json", "capybara-lock-" + resource.file(), []byte(`{"owner":"` + owner + `"}`)
}

// 移动或更新后, 网盘的下载节点可能短暂返回旧内容. 仅重试读回核对, nil 表示核对源文件已移走.
func (c Config) verifyFile(ctx context.Context, name string, want []byte) error {
	for _, delay := range [...]time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond, time.Second} {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return errTimeout
			case <-time.After(delay):
			}
		}
		got, _, err := c.get(ctx, name)
		if err != nil && err != ErrMissing {
			return err
		}
		if want == nil && err == ErrMissing || want != nil && err == nil && bytes.Equal(got, want) {
			return nil
		}
	}
	return errRead
}

// WriteLocked 的调用者先持久化 owner, 结束或中断恢复时都用 CleanupWrite 释放本次占用.
func (c Config) WriteLocked(ctx context.Context, resource Resource, method LockMethod, owner string, data []byte, expected string) error {
	if !method.Valid() {
		return errConditions
	}
	if !validOwner.MatchString(owner) {
		return errWriteLock
	}
	if limit, sizeErr := fileLimit(resource.file()); len(data) > limit {
		return sizeErr
	}
	src, lock, marker := method.markers(resource, owner)
	if err := c.put(ctx, src, marker, ""); err != nil {
		return err
	}
	if method == LockCopy {
		// 网盘可能先检查目标再执行 COPY. 保持各自的源文件直至写入结束, 先排除并发申请.
		if err := c.checkWriters(ctx, method.prefix(resource), src); err != nil {
			return err
		}
	}
	code, err := c.placeLock(ctx, method, src, lock)
	if err != nil {
		return err
	}
	// 网盘可能用 500 表示目标已存在. 以操作结果和锁的实际归属共同确认.
	if !method.created(code) {
		if _, _, err := c.get(ctx, lock); err != nil {
			return fmt.Errorf("创建 WebDAV 同步锁失败, HTTP %d", code)
		}
		return errWriteLock
	}
	if err := c.verifyFile(ctx, lock, marker); err != nil {
		return err
	}

	name := resource.file()
	before, tag, err := c.get(ctx, name)
	if err != nil && err != ErrMissing {
		return err
	}
	if err == ErrMissing && expected != "" || err == nil && contentVersion(before) != expected {
		return ErrChanged
	}
	if err := c.put(ctx, name, data, tag); err != nil {
		return err
	}
	return c.verifyFile(ctx, name, data)
}

// COPY 会保留源文件, 断开时操作也可能已提交. 按暂存文件、共享锁的顺序核对本次标记.
func (c Config) CleanupWrite(ctx context.Context, resource Resource, method LockMethod, owner string) error {
	if !method.Valid() || !validOwner.MatchString(owner) {
		return errWriteLock
	}
	src, lock, marker := method.markers(resource, owner)
	for _, name := range []string{src, lock} {
		data, _, err := c.get(ctx, name)
		if err == ErrMissing {
			continue
		}
		if err != nil {
			return err
		}
		if bytes.Equal(data, marker) {
			if err := c.deleteFile(ctx, name); err != nil {
				return err
			}
		}
	}
	return nil
}
